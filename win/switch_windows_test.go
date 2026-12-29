package main

import (
	"linkdesk/link"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func checkSwitchControls(t *testing.T) {
	t.Helper()
	clickButton := func(id int) { send(buttons[id], 0xf5, 0, 0) }
	m := func(id uint32, vk, scan uintptr) {
		if !recordSwitch(message{Window: buttons[idHotRecord], ID: id, WParam: vk, LParam: scan << 16}) {
			t.Fatal("recorder not active")
		}
	}
	if options.Hot != defaultSwitch() {
		t.Fatal("default")
	}
	clickButton(idHot)
	if options.Hot.Enabled || ui("IsWindowEnabled", buttons[idHotRecord]) != 0 || strings.Contains(returnHint(), "F12") {
		t.Fatal("disable")
	}
	clickButton(idEdge)
	if switchHint() == "" || options.Edge {
		t.Fatal("missing clipboard only hint")
	}
	clickButton(idEdge)
	clickButton(idHot)
	clickButton(idHotRecord)
	if !learning.Load() || recordSwitch(message{Window: edit, ID: 0x100, LParam: 0x20 << 16}) {
		t.Fatal("wrong recording scope")
	}
	m(0x100, 0x1b, 1)
	if hotRecording || options.Hot != defaultSwitch() {
		t.Fatal("Esc")
	}
	clickButton(idHotRecord)
	send(mainWindow, 0x111, idHotRecord|7<<16, buttons[idHotRecord])
	if hotRecording || learning.Load() {
		t.Fatal("focus loss")
	}
	clickButton(idHotRecord)
	m(0x20b, 2<<16, 0)
	if options.Hot.Scan != 516 {
		t.Fatal("mouse shortcut")
	}
	clickButton(idHotReset)
	if options.Hot != defaultSwitch() {
		t.Fatal("reset")
	}
	clickButton(idHotRecord)
	m(0x100, 0x11, 0x11d)
	m(0x100, 0x10, 0x2a)
	m(0x104, 0x12, 0x38)
	m(0x105, 0x12, 0x38)
	m(0x100, 0x78, 0x43)
	pref, err := readConfig(configFile)
	if err != nil || hotRecording || learning.Load() || pref.Hot.name() != "Ctrl+Shift+F9" || !strings.Contains(overlayHint(), pref.Hot.name()) || !strings.Contains(returnHint(), pref.Hot.name()) {
		t.Fatal("recorded shortcut", pref.Hot, err)
	}
}

func TestSwitchDefaultsAndUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"Side":-1,"Offset":25,"Edge":false,"Quick":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readConfig(path)
	if err != nil || p.Hot != defaultSwitch() || p.Shake || p.Edge || p.Quick || p.Offset != 25 {
		t.Fatal("migration", p, err)
	}
	p.Hot = switchKey{false, 0x20, link.Shift | link.Command}
	if writeConfig(path, p) != nil {
		t.Fatal("write")
	}
	got, e := readConfig(path)
	if e != nil || got.Hot != p.Hot || got.Hot.name() != "Shift+Win+D" {
		t.Fatal("disabled setting not retained", got, e)
	}
	p.Hot.Scan = 0x1d
	if writeConfig(path, p) != nil {
		t.Fatal("write")
	}
	got, e = readConfig(path)
	if e != nil || got.Hot != defaultSwitch() || got.Offset != 25 {
		t.Fatal("invalid shortcut fallback")
	}
}
func TestSwitchHotkeyRepeatAndDisable(t *testing.T) {
	for _, sc := range []int32{0x58, 0x43, 0x64, 0x76, 0x14b, 0x11c, 514, 515, 516} {
		var s switchState
		k := switchKey{true, sc, 0}
		if !k.valid() {
			t.Fatal(sc)
		}
		if eat, toggle := s.input(k, sc, true, false, false); !eat || !toggle {
			t.Fatal(sc)
		}
		k.Enabled = false
		for _, down := range []bool{true, true, false} {
			if eat, toggle := s.input(k, sc, down, true, false); !eat || toggle {
				t.Fatal("repeat or key up", sc)
			}
		}
		for _, down := range []bool{true, false} {
			if eat, toggle := s.input(k, sc, down, true, false); eat || toggle {
				t.Fatal("disabled", sc)
			}
		}
		k.Enabled = true
		if eat, toggle := s.input(k, sc, true, false, true); eat || toggle {
			t.Fatal("trigger while recording")
		}
	}
}
func TestSwitchModifiersAndReturn(t *testing.T) {
	k := switchKey{true, 0x43, link.Shift | link.Control}
	for _, remote := range []bool{true, false} {
		var s switchState
		for _, sc := range []int32{0x11d, 0x2a, 0x36} {
			s.input(k, sc, true, remote, false)
		}
		if eat, toggle := s.input(k, 0x43, true, remote, false); !eat || toggle != remote {
			t.Fatal("wrong switch direction")
		}
		s.input(k, 0x43, false, remote, false)
		s.input(k, 0x11d, false, remote, false)
		s.input(k, 0x2a, false, remote, false)
		if s.ready(time.Now()) {
			t.Fatal("second Shift still down")
		}
		s.input(k, 0x36, false, remote, false)
		if s.ready(time.Now()) == remote || s.ready(time.Now()) {
			t.Fatal("lost or repeated switch")
		}
	}
	var s switchState
	for _, sc := range []int32{0x1d, 0x2a, 0x38, 0x43, -0x38, 0x43, -0x43, -0x2a, -0x1d} {
		if eat, toggle := s.input(k, max(sc, -sc), sc > 0, true, false); eat || toggle {
			t.Fatal("extra modifier or held-key repeat")
		}
	}
}
func TestReleasedF12Forwarded(t *testing.T) {
	q := make(chan link.Frame, 8)
	for _, k := range []switchKey{{false, 0x58, 0}, {true, 0x43, 0}, {true, 0x58, link.Shift}} {
		current = &capture{settings: settings{Hot: k}, remote: true, output: q}
		defer func() { current = nil }()
		key := keyData{Virtual: 0x7b, Scan: 0x58}
		for _, down := range []int32{1, 0} {
			keyHook(0, 0x100, &key)
			key.Flags = 0x80
			select {
			case frame := <-q:
				if frame != (link.Frame{Kind: link.Key, X: 111, Y: down}) {
					t.Fatal(frame)
				}
			default:
				t.Fatal("F12 missing")
			}
		}
	}
}
