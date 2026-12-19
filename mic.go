//go:build !nomic

package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ============================================================================
// МИКРОФОН: мют при блокировке (включается флагом --mute-mic, по умолчанию выключен).
//
// Микрофон НЕ является устройством ввода в смысле evdev (/dev/input/event*):
// он отдаёт звук, а не нажатия, поэтому захват (EVIOCGRAB) его не блокирует.
//
// КАК ГЛУШИТСЯ (программно, железо микрофона не трогается):
//   Мютятся не само устройство-источник, а ПОТОКИ ЗАПИСИ приложений
//   (узлы PipeWire с media.class = Stream/Input/Audio). Приложения получают тишину,
//   а микрофон и его прошивка (мониторинг в наушники, сенсорный мют, подсветка)
//   остаются в том же состоянии, в каком были.
//
// ПОЧЕМУ НЕ `wpctl set-mute @DEFAULT_AUDIO_SOURCE@`:
//   Мют самого устройства-источника по умолчанию идёт через аппаратный микшер ALSA
//   (WirePlumber, api.alsa.soft-mixer = false: «hardware mixer for volume control
//   and mute»). У USB-микрофона с прошивкой, которая сама ведёт мют и мониторинг,
//   это ломало мониторинг в наушники до переподключения устройства.
//
// ОГРАНИЧЕНИЯ:
//   - потоки, появившиеся во время блокировки, подхватываются раз в micSweepEvery
//     (до 2 секунд они могут слышать микрофон);
//   - программы, которые читают микрофон напрямую через ALSA в обход PipeWire, не
//     глушатся;
//   - потоки, которые уже были заглушены до блокировки, не трогаем и не размьючиваем;
//   - нужны pw-dump и wpctl (пакет pipewire и wireplumber). Если их нет, микрофон
//     остаётся включённым, причина пишется в лог.
//
// ЧТОБЫ МИКРОФОН ГАРАНТИРОВАННО НЕ ТРОГАЛСЯ:
//  1. Ничего не делать: без --mute-mic мют не выполняется.
//  2. Собрать бинарник без мюта вообще: go build -tags nomic -o inputlock .
//     (вместо этого файла подставляется mic_off.go с пустыми функциями)
//  3. Либо закомментировать вызов micMute() в main.go (строка помечена
//     «МИКРОФОН») или удалить этот файл вместе с mic_off.go и убрать вызовы.
//
// Для голосового ассистента, который сам вызывает `inputlock lock` /
// `inputlock unlock`, оставьте мют выключенным: тогда микрофон слушает и во
// время блокировки. Учтите: любой, кто стоит рядом, может управлять ассистентом.
// ============================================================================

// micMuteBuilt: true, если мют микрофона вкомпилирован в этот бинарник.
const micMuteBuilt = true

const (
	micSweepEvery = 2 * time.Second
	micCmdTTL     = 3 * time.Second
)

// captureStream: поток записи приложения (Stream/Input/Audio).
type captureStream struct {
	ID     int
	Serial int64 // object.serial: уникален, в отличие от ID, который может переиспользоваться
	Name   string
}

func propInt(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

func propStr(v any) string {
	s, _ := v.(string)
	return s
}

// parseCaptureStreams достаёт потоки записи из вывода `pw-dump`.
// Отдельные объекты дампа могут иметь произвольную форму (metadata без info и т.п.),
// поэтому разбираем только то, что нужно.
func parseCaptureStreams(dump []byte) ([]captureStream, error) {
	var objs []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		Info *struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(dump, &objs); err != nil {
		return nil, err
	}
	var out []captureStream
	for _, o := range objs {
		if o.Type != "PipeWire:Interface:Node" || o.Info == nil {
			continue
		}
		if propStr(o.Info.Props["media.class"]) != "Stream/Input/Audio" {
			continue
		}
		name := propStr(o.Info.Props["application.name"])
		if name == "" {
			name = propStr(o.Info.Props["node.name"])
		}
		out = append(out, captureStream{o.ID, propInt(o.Info.Props["object.serial"]), name})
	}
	return out, nil
}

// streamMuter глушит потоки записи и помнит, какие заглушил именно он.
type streamMuter struct {
	owned  map[int]int64 // id -> serial: заглушено нами
	seen   map[int]int64 // id -> serial: уже решили (в т.ч. «не наше, было заглушено»)
	warned bool
}

func newStreamMuter() *streamMuter {
	return &streamMuter{owned: map[int]int64{}, seen: map[int]int64{}}
}

func dumpStreams() ([]captureStream, error) {
	out, err := runCmd(micCmdTTL, "pw-dump")
	if err != nil {
		return nil, err
	}
	return parseCaptureStreams(out)
}

// sweep глушит новые потоки записи. stop прерывает обход между потоками.
func (m *streamMuter) sweep(stop <-chan struct{}) {
	streams, err := dumpStreams()
	if err != nil {
		if !m.warned {
			logf("мют микрофона: pw-dump недоступен, потоки записи не заглушены: %v", err)
			m.warned = true
		}
		return
	}
	alive := map[int]bool{}
	for _, s := range streams {
		alive[s.ID] = true
	}
	for id := range m.seen { // забываем исчезнувшие потоки (ID могут переиспользоваться)
		if !alive[id] {
			delete(m.seen, id)
			delete(m.owned, id)
		}
	}
	for _, s := range streams {
		select {
		case <-stop:
			return
		default:
		}
		if serial, ok := m.seen[s.ID]; ok && serial == s.Serial {
			continue
		}
		m.seen[s.ID] = s.Serial
		id := strconv.Itoa(s.ID)
		vol, err := runCmd(micCmdTTL, "wpctl", "get-volume", id)
		if err != nil {
			logf("мют микрофона: wpctl get-volume %s: %v", id, err)
			delete(m.seen, s.ID) // попробуем снова на следующем обходе
			continue
		}
		if strings.Contains(string(vol), "[MUTED]") {
			continue // уже заглушён до нас: не наше, не возвращаем
		}
		if _, err := runCmd(micCmdTTL, "wpctl", "set-mute", id, "1"); err != nil {
			logf("мют микрофона: не удалось заглушить поток %s (%s): %v", id, s.Name, err)
			delete(m.seen, s.ID)
			continue
		}
		m.owned[s.ID] = s.Serial
		logf("поток записи заглушён: %s (id %d)", s.Name, s.ID)
	}
}

// release возвращает звук потокам, которые заглушили мы.
func (m *streamMuter) release() {
	current := map[int]int64{}
	verified := true
	if streams, err := dumpStreams(); err == nil {
		for _, s := range streams {
			current[s.ID] = s.Serial
		}
	} else {
		verified = false // не можем сверить serial: лучше размьютить, чем оставить глухим
	}
	n := 0
	for id, serial := range m.owned {
		if verified {
			if cur, ok := current[id]; !ok || cur != serial {
				continue // поток закрылся или ID занят другим потоком
			}
		}
		if _, err := runCmd(micCmdTTL, "wpctl", "set-mute", strconv.Itoa(id), "0"); err == nil {
			n++
		}
	}
	if len(m.owned) > 0 {
		logf("потоков записи возвращено: %d из %d", n, len(m.owned))
	}
}

// micMute начинает глушить потоки записи (в фоне, не блокируя вызывающего) и
// возвращает функцию, которая останавливает мют и возвращает звук.
func micMute() (restore func()) {
	m := newStreamMuter()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(micSweepEvery)
		defer t.Stop()
		for {
			m.sweep(stop)
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
			m.release()
		})
	}
}
