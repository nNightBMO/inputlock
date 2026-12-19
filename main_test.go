package main

import (
	"strings"
	"testing"
)

func TestCombo(t *testing.T) {
	c, err := parseCombo("META+ALT+L")
	if err != nil {
		t.Fatal(err)
	}
	if !c.match(map[uint16]bool{126: true, 56: true, 38: true}) {
		t.Error("RIGHTMETA+LEFTALT+L должна срабатывать")
	}
	if c.match(map[uint16]bool{125: true, 38: true}) {
		t.Error("без ALT срабатывать не должна")
	}
	if c.match(map[uint16]bool{}) {
		t.Error("пустой набор не должен срабатывать")
	}
	if _, err := parseCombo("META+NOPE"); err == nil {
		t.Error("ожидалась ошибка на неизвестную клавишу")
	}
}

func TestIoctlNumbers(t *testing.T) {
	// эталонные значения из linux/input.h
	if eviocGRAB != 0x40044590 {
		t.Errorf("EVIOCGRAB = %#x", eviocGRAB)
	}
	if eviocGBIT(0, 4) != 0x80044520 {
		t.Errorf("EVIOCGBIT(0,4) = %#x", eviocGBIT(0, 4))
	}
	if eviocGNAME(256) != 0x81004506 {
		t.Errorf("EVIOCGNAME(256) = %#x", eviocGNAME(256))
	}
	if eviocGKEY(96) != 0x80604518 {
		t.Errorf("EVIOCGKEY(96) = %#x", eviocGKEY(96))
	}
}

func TestPolicy(t *testing.T) {
	cases := []struct {
		name    string
		exempt  string
		grab    string
		dev     string
		virtual bool
		want    bool
	}{
		{"физическое не исключается никогда", "all", "", "AT Translated Set 2 keyboard", false, false},
		{"all: виртуальное исключается", "all", "", "ydotoold virtual device", true, true},
		{"пустая строка = all", "", "", "ydotoold virtual device", true, true},
		{"none: виртуальное захватывается", "none", "", "ydotoold virtual device", true, false},
		{"список: совпало", "ydotool", "", "ydotoold virtual device", true, true},
		{"список: не совпало", "ydotool", "", "keyd virtual keyboard", true, false},
		{"регистр не важен", "YDOTOOL", "", "ydotoold virtual device", true, true},
		{"grab перебивает all", "all", "keyd,kanata", "keyd virtual keyboard", true, false},
		{"grab не трогает остальные", "all", "keyd", "ydotoold virtual device", true, true},
		{"grab перебивает список", "keyd", "keyd", "keyd virtual keyboard", true, false},
	}
	for _, c := range cases {
		p := parsePolicy(c.exempt, c.grab)
		if got := p.exempts(c.dev, c.virtual); got != c.want {
			t.Errorf("%s: exempts(%q, %v) = %v, ожидалось %v", c.name, c.dev, c.virtual, got, c.want)
		}
	}
}

func TestMPRISParsing(t *testing.T) {
	list := `org.mpris.MediaPlayer2.playerctld    - -      -      (activatable) - -
org.mpris.MediaPlayer2.spotify       86492 spotify user :1.599 user@1000.service - -
org.mpris.MediaPlayer2.vlc           86500 vlc     user :1.600 user@1000.service - -
org.example.NotAPlayer               86501 other   user :1.601 user@1000.service - -`
	got := parseMPRISPlayers([]byte(list))
	want := []string{"org.mpris.MediaPlayer2.spotify", "org.mpris.MediaPlayer2.vlc"}
	if len(got) != len(want) {
		t.Fatalf("плееры: %v, ожидалось %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("плеер %d: %q, ожидалось %q", i, got[i], want[i])
		}
	}

	for in, want := range map[string]string{
		`s "Playing"`: "Playing",
		`s "Paused"`:  "Paused",
		`s "Stopped"`: "Stopped",
	} {
		if got := parseMPRISString([]byte(in + "\n")); got != want {
			t.Errorf("parseMPRISString(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestDaemonArgs(t *testing.T) {
	o := options{muteMic: true, noResume: true}
	args := strings.Join(o.daemonArgs(), " ")
	for _, want := range []string{"--mute-mic", "--no-resume"} {
		if !strings.Contains(args, want) {
			t.Errorf("daemonArgs() = %q, нет %q", args, want)
		}
	}
	if strings.Contains(args, "--no-mic") {
		t.Errorf("daemonArgs() = %q, не должен содержать устаревший --no-mic", args)
	}

	if args := strings.Join((options{}).daemonArgs(), " "); strings.Contains(args, "--mute-mic") || strings.Contains(args, "--no-resume") {
		t.Errorf("по умолчанию daemonArgs() = %q, флаги не ожидались", args)
	}
}
