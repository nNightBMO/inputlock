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
