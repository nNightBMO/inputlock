// inputlock: тихая блокировка всего физического ввода на Linux (evdev, EVIOCGRAB).
//
// Берёт эксклюзивный захват на физических /dev/input/event*: композитор и любые
// программы перестают получать события клавиатур, мышей, тачпадов, тачскринов,
// кнопок питания и т.д. Сам читает сырые события и ждёт секретную комбинацию.
// Как только она нажата и клавиши отпущены, захват снимается.
//
// Виртуальные (uinput) устройства по умолчанию НЕ захватываются: агенты, которые
// вводят текст через ydotool/uinput, продолжают работать. См. policy ниже.
//
// Файлы проекта:
//
//	main.go     ядро: захват, комбинация, демон, команды
//	media.go    пауза играющих MPRIS-плееров и их возобновление после разблокировки
//	mic.go      мют микрофона, только по --mute-mic (сборка по умолчанию)
//	mic_off.go  заглушки вместо mic.go (сборка с -tags nomic)
//
// Если процесс умирает, ядро само снимает захват.
package main

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	evKey = 1
	evRel = 2
	evAbs = 3
	evSw  = 5

	defaultCombo = "META+ALT+L"

	// uinput-устройства (ydotool, kanata, keyd, ...) лежат здесь. Bluetooth-HID
	// (uhid) лежит в /sys/devices/virtual/misc/uhid/, это физический ввод,
	// поэтому проверяем именно этот префикс, а не весь /sys/devices/virtual/.
	uinputSysPrefix = "/sys/devices/virtual/input/"
)

// ---- ioctl ----------------------------------------------------------------

const (
	iocWrite = 1
	iocRead  = 2
)

func ioc(dir, typ, nr, size uintptr) uintptr {
	return dir<<30 | size<<16 | typ<<8 | nr
}

var eviocGRAB = ioc(iocWrite, 'E', 0x90, 4)

func eviocGBIT(ev, n uintptr) uintptr { return ioc(iocRead, 'E', 0x20+ev, n) }
func eviocGNAME(n uintptr) uintptr    { return ioc(iocRead, 'E', 0x06, n) }
func eviocGKEY(n uintptr) uintptr     { return ioc(iocRead, 'E', 0x18, n) }

func ioctlVal(fd, req, val uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, val); e != 0 {
		return e
	}
	return nil
}

func ioctlPtr(fd, req uintptr, p unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p)); e != 0 {
		return e
	}
	return nil
}

// ---- устройство -----------------------------------------------------------

var (
	tsz = int(unsafe.Sizeof(syscall.Timeval{}))
	esz = tsz + 8 // struct input_event: timeval, u16 type, u16 code, s32 value
)

type dev struct {
	path    string
	name    string
	virtual bool
	f       *os.File
	pressed map[uint16]bool
}

type evMsg struct {
	d    *dev
	code uint16
	val  int32
}

func openDev(path string) (*dev, error) {
	// O_NONBLOCK + os.File: чтение идёт через netpoller, Close() будит читателя.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return &dev{path: path, f: f, pressed: map[uint16]bool{}}, nil
}

func (d *dev) ctlVal(req, val uintptr) error {
	rc, err := d.f.SyscallConn()
	if err != nil {
		return err
	}
	var ierr error
	if err := rc.Control(func(fd uintptr) { ierr = ioctlVal(fd, req, val) }); err != nil {
		return err
	}
	return ierr
}

func (d *dev) ctlPtr(req uintptr, p unsafe.Pointer) error {
	rc, err := d.f.SyscallConn()
	if err != nil {
		return err
	}
	var ierr error
	if err := rc.Control(func(fd uintptr) { ierr = ioctlPtr(fd, req, p) }); err != nil {
		return err
	}
	return ierr
}

func (d *dev) hasType(t uint) bool {
	var b [4]byte
	if err := d.ctlPtr(eviocGBIT(0, 4), unsafe.Pointer(&b[0])); err != nil {
		return false
	}
	return b[t/8]>>(t%8)&1 == 1
}

func (d *dev) readName() string {
	var b [256]byte
	if err := d.ctlPtr(eviocGNAME(256), unsafe.Pointer(&b[0])); err != nil {
		return "?"
	}
	if i := strings.IndexByte(string(b[:]), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b[:])
}

func (d *dev) keysHeld() bool {
	var k [96]byte // KEY_MAX = 0x2ff -> 768 бит
	if err := d.ctlPtr(eviocGKEY(96), unsafe.Pointer(&k[0])); err != nil {
		return false
	}
	for _, b := range k {
		if b != 0 {
			return true
		}
	}
	return false
}

// read крутится в своей горутине; события шлёт в общий канал.
func (d *dev) read(events chan<- evMsg, gone chan<- *dev) {
	buf := make([]byte, esz*64)
	for {
		n, err := d.f.Read(buf)
		if err != nil {
			gone <- d
			return
		}
		for off := 0; off+esz <= n; off += esz {
			typ := binary.NativeEndian.Uint16(buf[off+tsz:])
			if typ != evKey {
				continue
			}
			code := binary.NativeEndian.Uint16(buf[off+tsz+2:])
			val := int32(binary.NativeEndian.Uint32(buf[off+tsz+4:]))
			if val == 2 { // автоповтор
				continue
			}
			events <- evMsg{d, code, val}
		}
	}
}

// isVirtual: создано ли устройство через uinput (смотрим, куда ведёт симлинк в sysfs).
// Если sysfs прочитать не удалось, считаем устройство физическим (безопаснее: блокируем).
func isVirtual(eventPath string) bool {
	real, err := filepath.EvalSymlinks("/sys/class/input/" + filepath.Base(eventPath))
	if err != nil {
		return false
	}
	return strings.HasPrefix(real, uinputSysPrefix)
}

// ---- политика исключений для виртуального ввода ---------------------------

// policy решает, какие uinput-устройства НЕ захватывать.
//
//	exempt = all (по умолчанию): не трогать ни одно виртуальное устройство,
//	         чтобы агенты (ydotool и т.п.) могли вводить текст и кликать;
//	exempt = none: захватывать и виртуальные;
//	exempt = a,b : не трогать только виртуальные, в имени которых есть a или b;
//	grab         : виртуальные с такими подстроками в имени захватывать всегда
//	               (нужно для ремапперов keyd/kanata/xremap, иначе их выход
//	               останется живым и блокировка будет дырявой).
type policy struct {
	all, none    bool
	exempt, grab []string
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePolicy(exemptSpec, grabSpec string) policy {
	p := policy{grab: splitList(grabSpec)}
	switch strings.ToLower(strings.TrimSpace(exemptSpec)) {
	case "", "all":
		p.all = true
	case "none":
		p.none = true
	default:
		p.exempt = splitList(exemptSpec)
	}
	return p
}

func (p policy) exempts(name string, virtual bool) bool {
	if !virtual || p.none {
		return false
	}
	n := strings.ToLower(name)
	for _, g := range p.grab {
		if strings.Contains(n, g) {
			return false
		}
	}
	if p.all {
		return true
	}
	for _, e := range p.exempt {
		if strings.Contains(n, e) {
			return true
		}
	}
	return false
}

// anyKeysHeld: удерживается ли сейчас клавиша на устройстве, которое мы захватим.
func anyKeysHeld(pol policy) bool {
	paths, _ := filepath.Glob("/dev/input/event*")
	for _, p := range paths {
		d, err := openDev(p)
		if err != nil {
			continue
		}
		skip := pol.exempts(d.readName(), isVirtual(p))
		held := !skip && d.keysHeld()
		d.f.Close()
		if held {
			return true
		}
	}
	return false
}

func waitKeysReleased(pol policy, max time.Duration) {
	end := time.Now().Add(max)
	for anyKeysHeld(pol) && time.Now().Before(end) {
		time.Sleep(30 * time.Millisecond)
	}
}

// ---- комбинация -----------------------------------------------------------

type combo [][]uint16 // каждая группа: достаточно любой из клавиш

var keyTable = map[string][]uint16{
	"META": {125, 126}, "SUPER": {125, 126},
	"ALT": {56, 100}, "CTRL": {29, 97}, "SHIFT": {42, 54},
	"ESC": {1}, "TAB": {15}, "ENTER": {28}, "SPACE": {57}, "BACKSPACE": {14},
	"CAPSLOCK": {58}, "NUMLOCK": {69}, "SCROLLLOCK": {70}, "PAUSE": {119},
	"HOME": {102}, "UP": {103}, "PAGEUP": {104}, "LEFT": {105}, "RIGHT": {106},
	"END": {107}, "DOWN": {108}, "PAGEDOWN": {109}, "INSERT": {110}, "DELETE": {111},
	"1": {2}, "2": {3}, "3": {4}, "4": {5}, "5": {6}, "6": {7}, "7": {8},
	"8": {9}, "9": {10}, "0": {11},
	"Q": {16}, "W": {17}, "E": {18}, "R": {19}, "T": {20}, "Y": {21}, "U": {22},
	"I": {23}, "O": {24}, "P": {25},
	"A": {30}, "S": {31}, "D": {32}, "F": {33}, "G": {34}, "H": {35}, "J": {36},
	"K": {37}, "L": {38},
	"Z": {44}, "X": {45}, "C": {46}, "V": {47}, "B": {48}, "N": {49}, "M": {50},
	"F1": {59}, "F2": {60}, "F3": {61}, "F4": {62}, "F5": {63}, "F6": {64},
	"F7": {65}, "F8": {66}, "F9": {67}, "F10": {68}, "F11": {87}, "F12": {88},
}

func parseCombo(spec string) (combo, error) {
	var c combo
	for _, part := range strings.Split(strings.ToUpper(spec), "+") {
		part = strings.TrimSpace(part)
		codes, ok := keyTable[part]
		if !ok {
			return nil, fmt.Errorf("неизвестная клавиша в комбинации: %q", part)
		}
		c = append(c, codes)
	}
	if len(c) == 0 {
		return nil, fmt.Errorf("пустая комбинация")
	}
	return c, nil
}

func (c combo) match(pressed map[uint16]bool) bool {
	for _, group := range c {
		ok := false
		for _, k := range group {
			if pressed[k] {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// ---- лог и внешние команды ------------------------------------------------

func runtimeDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	return "/tmp"
}

func lockPath() string { return filepath.Join(runtimeDir(), "inputlock.lock") }
func logPath() string  { return filepath.Join(runtimeDir(), "inputlock.log") }

func logf(format string, a ...any) {
	f, err := os.OpenFile(logPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

// runCmd запускает внешнюю команду с таймаутом: зависший wpctl/busctl
// не должен задерживать блокировку.
func runCmd(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// ---- демон ----------------------------------------------------------------

type options struct {
	combo    string
	timeout  time.Duration
	muteMic  bool   // глушить микрофон (по умолчанию НЕ глушим, см. mic.go)
	noMedia  bool   // не трогать медиа вообще: ни паузы, ни возобновления
	noResume bool   // ставить на паузу, но после разблокировки не возобновлять
	exempt   string // all | none | подстроки имён (см. policy)
	grabVirt string // виртуальные устройства, которые всё равно захватывать
}

func (o options) daemonArgs() []string {
	a := []string{"run", "--combo", o.combo,
		"--timeout", strconv.Itoa(int(o.timeout / time.Second)),
		"--exempt-virtual", o.exempt}
	if o.grabVirt != "" {
		a = append(a, "--grab-virtual", o.grabVirt)
	}
	if o.muteMic {
		a = append(a, "--mute-mic")
	}
	if o.noMedia {
		a = append(a, "--no-media")
	}
	if o.noResume {
		a = append(a, "--no-resume")
	}
	return a
}

type locker struct {
	opt    options
	combo  combo
	pol    policy
	devs   map[string]*dev
	skip   map[string]bool // уже решено не захватывать (исключения, непригодные)
	events chan evMsg
	gone   chan *dev
}

func (l *locker) pressed() map[uint16]bool {
	all := map[uint16]bool{}
	for _, d := range l.devs {
		for k := range d.pressed {
			all[k] = true
		}
	}
	return all
}

// scan захватывает новые устройства. Возвращает, сколько устройств
// не удалось открыть из-за прав доступа.
func (l *locker) scan() (permDenied int) {
	paths, _ := filepath.Glob("/dev/input/event*")
	present := map[string]bool{}
	for _, p := range paths {
		present[p] = true
		if l.devs[p] != nil || l.skip[p] {
			continue
		}
		d, err := openDev(p)
		if err != nil {
			if os.IsPermission(err) {
				permDenied++
			}
			continue
		}
		if !(d.hasType(evKey) || d.hasType(evRel) || d.hasType(evAbs) || d.hasType(evSw)) {
			d.f.Close()
			l.skip[p] = true
			continue
		}
		d.name = d.readName()
		d.virtual = isVirtual(p)
		if l.pol.exempts(d.name, d.virtual) {
			logf("исключено (виртуальное) %s (%s)", p, d.name)
			d.f.Close()
			l.skip[p] = true
			continue
		}
		if err := d.ctlVal(eviocGRAB, 1); err != nil {
			// EBUSY: уже захвачено другой программой (keyd, kanata...)
			logf("не захвачено %s (%s): %v", p, d.name, err)
			d.f.Close()
			l.skip[p] = true
			continue
		}
		l.devs[p] = d
		logf("захвачено %s (%s)", p, d.name)
		go d.read(l.events, l.gone)
	}
	for p := range l.skip { // чтобы переподключённое устройство пробовалось снова
		if !present[p] {
			delete(l.skip, p)
		}
	}
	return
}

func (l *locker) remove(d *dev) {
	if l.devs[d.path] == d {
		delete(l.devs, d.path)
		d.f.Close()
		logf("устройство ушло %s (%s)", d.path, d.name)
	}
}

func (l *locker) apply(m evMsg) bool {
	if l.devs[m.d.path] != m.d {
		return false
	}
	switch m.val {
	case 1:
		m.d.pressed[m.code] = true
		return l.combo.match(l.pressed())
	case 0:
		delete(m.d.pressed, m.code)
	}
	return false
}

// drain поглощает отпускание клавиш, чтобы композитор не увидел «хвост».
func (l *locker) drain(max time.Duration) {
	end := time.After(max)
	for len(l.pressed()) > 0 {
		select {
		case m := <-l.events:
			l.apply(m)
		case d := <-l.gone:
			l.remove(d)
		case <-end:
			return
		}
	}
}

func (l *locker) releaseAll() {
	for p, d := range l.devs {
		_ = d.ctlVal(eviocGRAB, 0)
		d.f.Close()
		delete(l.devs, p)
	}
}

func (l *locker) run() {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// ждём отпускания клавиш, иначе у композитора «залипнет» модификатор
	waitKeysReleased(l.pol, 5*time.Second)

	// ЗАХВАТ ПЕРВЫМ ДЕЛОМ: всё остальное (микрофон, медиа) делается уже под замком.
	denied := l.scan()
	if len(l.devs) == 0 && denied > 0 {
		logf("нет доступа к /dev/input (устройств: %d): добавьте пользователя в группу input", denied)
		os.Exit(1)
	}
	logf("заблокировано, устройств: %d; мют микрофона: запрошен=%v, вкомпилирован=%v",
		len(l.devs), l.opt.muteMic, micMuteBuilt)

	// МИКРОФОН (см. mic.go): по умолчанию микрофон НЕ трогаем. Микрофон не
	// evdev-устройство и захватом не блокируется. Мют (--mute-mic) программный:
	// глушатся потоки записи приложений, само устройство и его прошивка не трогаются
	// (мют устройства через wpctl шёл в аппаратный микшер и ломал мониторинг USB-микрофона).
	// Убрать мют из кода совсем: закомментируйте строку `restoreMic = micMute()` ниже
	// или соберите с -tags nomic (тогда --mute-mic не действует).
	var restoreMic func()
	if l.opt.muteMic {
		if !micMuteBuilt {
			logf("--mute-mic игнорируется: бинарник собран с -tags nomic")
		}
		restoreMic = micMute() // МИКРОФОН: закомментируйте эту строку, чтобы убрать мют из кода
	}

	// МЕДИА (см. media.go): пауза играющих MPRIS-плееров в фоне, чтобы не задерживать
	// цикл; при разблокировке те же плееры запускаются обратно.
	var pausedCh chan []string
	if !l.opt.noMedia {
		pausedCh = make(chan []string, 1)
		go func() { pausedCh <- pauseMedia() }()
	}

	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var deadline <-chan time.Time
	if l.opt.timeout > 0 {
		deadline = time.After(l.opt.timeout)
	}

	graceful := false
loop:
	for {
		select {
		case m := <-l.events:
			if l.apply(m) {
				logf("комбинация разблокировки")
				graceful = true
				break loop
			}
		case d := <-l.gone:
			l.remove(d)
		case <-tick.C:
			l.scan()
		case <-deadline:
			logf("сработал таймаут")
			graceful = true
			break loop
		case <-sig:
			logf("получен сигнал")
			break loop
		}
	}
	if graceful {
		l.drain(5 * time.Second)
	}
	l.releaseAll()
	if restoreMic != nil {
		restoreMic()
	}
	if pausedCh != nil && !l.opt.noResume {
		select { // пауза в фоне могла ещё не закончиться, если разблокировали сразу
		case paused := <-pausedCh:
			resumeMedia(paused)
		case <-time.After(3 * time.Second):
			logf("не дождался результата паузы медиа, возобновлять нечего")
		}
	}
	logf("разблокировано")
}

// ---- команды --------------------------------------------------------------

// runningPID: работает ли демон (он держит flock на lock-файле) и его PID.
func runningPID() (int, bool) {
	f, err := os.OpenFile(lockPath(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		buf := make([]byte, 32)
		n, _ := f.Read(buf)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
		return pid, true
	}
	return 0, false // замок взяли и закрытием файла отпустим
}

func cmdRun(o options) {
	c, err := parseCombo(o.combo)
	if err != nil {
		fatal("%v", err)
	}
	f, err := os.OpenFile(lockPath(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		fatal("lock-файл: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fatal("уже запущен")
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	// f остаётся открытым до конца процесса: на нём висит flock

	l := &locker{
		opt: o, combo: c, pol: parsePolicy(o.exempt, o.grabVirt),
		devs: map[string]*dev{}, skip: map[string]bool{},
		events: make(chan evMsg, 256), gone: make(chan *dev, 32),
	}
	l.run()
}

// preflight: есть ли вообще доступ к устройствам ввода. Без него блокировка
// молча ничего бы не сделала, а это хуже ошибки.
func preflight() error {
	paths, _ := filepath.Glob("/dev/input/event*")
	if len(paths) == 0 {
		return fmt.Errorf("нет устройств /dev/input/event*")
	}
	for _, p := range paths {
		if f, err := os.Open(p); err == nil {
			f.Close()
			return nil
		}
	}
	return fmt.Errorf("нет доступа к /dev/input: sudo usermod -aG input $USER и перелогиньтесь")
}

func startDaemon(o options) {
	if _, err := parseCombo(o.combo); err != nil {
		fatal("%v", err)
	}
	if err := preflight(); err != nil {
		if p, e := exec.LookPath("notify-send"); e == nil { // из бинда терминала нет
			_ = exec.Command(p, "inputlock", err.Error()).Run()
		}
		fatal("%v", err)
	}
	self, err := os.Executable()
	if err != nil {
		fatal("%v", err)
	}
	runArgs := append([]string{self}, o.daemonArgs()...)

	lf, _ := os.OpenFile(logPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	spawn := func(name string, args []string) (*exec.Cmd, error) {
		c := exec.Command(name, args...)
		c.Stdout, c.Stderr = lf, lf
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return c, c.Start()
	}

	// Предпочтительно под systemd-inhibit (без suspend/idle/кнопки питания/крышки).
	if inh, err := exec.LookPath("systemd-inhibit"); err == nil {
		args := append([]string{
			"--what=idle:sleep:handle-power-key:handle-suspend-key:handle-hibernate-key:handle-lid-switch",
			"--who=inputlock", "--why=Ввод заблокирован", "--mode=block",
		}, runArgs...)
		if c, err := spawn(inh, args); err == nil {
			done := make(chan struct{})
			go func() { _ = c.Wait(); close(done) }()
			select {
			case <-time.After(800 * time.Millisecond):
				return // жив: демон работает под inhibit
			case <-done:
				logf("systemd-inhibit завершился сразу, запускаю без него")
			}
		}
	}
	c, err := spawn(runArgs[0], runArgs[1:])
	if err != nil {
		fatal("не удалось запустить демон: %v", err)
	}
	_ = c.Process.Release()
}

// stopDaemon: SIGTERM демону; он сразу снимает захват, возвращает микрофон
// (если глушили) и возобновляет медиа.
func stopDaemon(pid int) {
	if pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
}

func fatal(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "inputlock: "+format+"\n", a...)
	os.Exit(1)
}

const usage = `использование: inputlock <команда> [флаги]

команды:
  toggle   включить, а если уже включено, выключить
  lock     включить (ничего не делает, если уже включено): для скриптов и голоса
  unlock   выключить (ничего не делает, если уже выключено)
  status   печатает locked/unlocked; код выхода 0, если заблокировано
  test     как toggle, но с авто-разблокировкой через 30 секунд

флаги:
  --combo META+ALT+L        комбинация разблокировки
  --timeout SEC             авто-разблокировка через SEC секунд (0 = никогда)
  --exempt-virtual all|none|a,b   виртуальные (uinput) устройства, которые не трогаем (по умолчанию all)
  --grab-virtual a,b        виртуальные устройства, которые захватывать всегда (keyd, kanata...)
  --mute-mic                глушить микрофон на время блокировки (по умолчанию не трогаем)
  --no-media                не трогать медиа (ни паузы, ни возобновления)
  --no-resume               ставить медиа на паузу, но после разблокировки не возобновлять
  --no-mic                  устаревший флаг, ничего не делает (микрофон и так не глушится)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet("inputlock", flag.ExitOnError)
	var o options
	var timeoutSec int
	fs.StringVar(&o.combo, "combo", defaultCombo, "")
	fs.IntVar(&timeoutSec, "timeout", 0, "")
	fs.StringVar(&o.exempt, "exempt-virtual", "all", "")
	fs.StringVar(&o.grabVirt, "grab-virtual", "", "")
	fs.BoolVar(&o.muteMic, "mute-mic", false, "")
	fs.BoolVar(&o.noMedia, "no-media", false, "")
	fs.BoolVar(&o.noResume, "no-resume", false, "")
	// совместимость: раньше мют был по умолчанию и отключался этим флагом;
	// существующие кейбинды с --no-mic продолжают работать
	_ = fs.Bool("no-mic", false, "")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[2:])

	if cmd == "test" {
		if timeoutSec == 0 {
			timeoutSec = 30
		}
		cmd = "toggle"
	}
	o.timeout = time.Duration(timeoutSec) * time.Second

	pid, running := runningPID()
	switch cmd {
	case "toggle":
		if running {
			stopDaemon(pid)
		} else {
			startDaemon(o)
		}
	case "lock":
		if !running {
			startDaemon(o)
		}
	case "unlock":
		if running {
			stopDaemon(pid)
		}
	case "status":
		if running {
			fmt.Println("locked")
			return
		}
		fmt.Println("unlocked")
		os.Exit(1)
	case "run": // внутренняя: сам демон
		if running {
			fatal("уже запущен")
		}
		cmdRun(o)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}
