package main

import "testing"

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

func TestParseMPRISNames(t *testing.T) {
	out := `:1.10                                       1234 systemd         user :1.10 user@1000.service -       -
org.freedesktop.Notifications              1500 mako            user :1.15 user@1000.service -       -
org.mpris.MediaPlayer2.firefox.instance_1_94 2222 firefox        user :1.42 session-3.scope   session -
org.mpris.MediaPlayer2.spotify              3333 spotify         user :1.50 session-3.scope   session -
`
	got := parseMPRISNames(out)
	if len(got) != 2 || got[0] != "org.mpris.MediaPlayer2.firefox.instance_1_94" || got[1] != "org.mpris.MediaPlayer2.spotify" {
		t.Errorf("parseMPRISNames = %v", got)
	}
	if len(parseMPRISNames("")) != 0 {
		t.Error("пустой вывод должен давать пустой список")
	}
}

func TestParsePlaybackStatus(t *testing.T) {
	for in, want := range map[string]string{
		"s \"Playing\"\n": "Playing",
		"s \"Paused\"\n":  "Paused",
		"s \"Stopped\"":   "Stopped",
		"":                "",
		"i 5":             "",
	} {
		if got := parsePlaybackStatus(in); got != want {
			t.Errorf("parsePlaybackStatus(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestDaemonArgs(t *testing.T) {
	has := func(args []string, s string) bool {
		for _, a := range args {
			if a == s {
				return true
			}
		}
		return false
	}
	def := options{combo: "META+ALT+L", exempt: "all"}.daemonArgs()
	if has(def, "--no-mic") || has(def, "--no-media") || has(def, "--no-resume") {
		t.Errorf("по умолчанию лишних флагов быть не должно: %v", def)
	}
	all := options{combo: "A", exempt: "all", noMic: true, noMedia: true, noResume: true}.daemonArgs()
	for _, f := range []string{"--no-mic", "--no-media", "--no-resume"} {
		if !has(all, f) {
			t.Errorf("ожидался флаг %s в %v", f, all)
		}
	}
	if has(all, "--mute-mic") {
		t.Error("устаревший --mute-mic в демон передаваться не должен")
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
