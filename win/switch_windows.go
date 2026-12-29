package main

import (
	"fmt"
	"linkdesk/link"
	"strings"
	"sync/atomic"
	"time"
)

type switchKey struct {
	Enabled bool
	Scan    int32
	Mods    uint8
}

func defaultSwitch() switchKey { return switchKey{true, 0x58, 0} }
func (k switchKey) valid() bool {
	return link.Shortcut(k).Valid()
}
func (k switchKey) name() string {
	if k.Scan >= 0x64 && k.Scan <= 0x6e || k.Scan == 0x76 {
		n := k.Scan - 0x64 + 13
		if k.Scan == 0x76 {
			n = 24
		}
		prefix := strings.TrimSuffix(link.SourceName(0x58, k.Mods), "F12")
		return strings.ReplaceAll(prefix, " ", "") + fmt.Sprintf("F%d", n)
	}
	return strings.ReplaceAll(link.SourceName(k.Scan, k.Mods), " + ", "+")
}
func (k switchKey) matches(sc int32, mods uint8) bool {
	return k.Enabled && sc != 0 && k.Scan == sc && k.Mods == mods
}
func returnKey() switchKey {
	if remote && activeHot.valid() {
		return activeHot
	}
	return options.Hot
}
func returnHint() string {
	key := returnKey()
	if !key.Enabled {
		return "正在控制 Mac。把指针推过相邻边缘返回 Windows。"
	}
	return "正在控制 Mac。按 " + key.name() + " 返回 Windows。"
}
func overlayHint() string {
	const emergency = "    ·    Ctrl+Alt+Shift+F12 紧急断开"
	key := returnKey()
	if !key.Enabled {
		return "Mac    ·    贴边返回" + emergency
	}
	return "Mac    ·    " + key.name() + " 返回" + emergency
}
func overlayWidth() int {
	return min(620, max(390, 48+len(overlayHint())*7))
}
func switchHint() string {
	if hotRecording {
		return "请按新快捷键。Esc 取消。Ctrl+Alt+Shift+F12 固定用于紧急断开。"
	}
	if !options.Edge && !options.Hot.Enabled {
		return "两种切换都已关闭，键鼠留在 Windows。可单独使用剪贴板。"
	}
	if options.Hot.Enabled {
		for _, r := range options.Rules {
			if options.Hot.matches(r.From, r.Mods) {
				return "切换快捷键与按键映射相同，切换优先。关闭或改键后映射生效。"
			}
		}
	}
	return ""
}

var hotRecording bool
var learning atomic.Bool

func cancelRecording() {
	hotRecording = false
	recording = false
	recordKeys = nil
	learning.Store(false)
}
func recordSwitch(m message) bool {
	if !hotRecording || m.Window != buttons[idHotRecord] {
		return false
	}
	var sc int32
	switch m.ID {
	case 0x207:
		sc = link.MouseSource + 2
	case 0x20b:
		sc = link.MouseSource + 2 + int32(m.WParam>>16)
	case 0x100, 0x101, 0x104, 0x105:
		down := m.ID == 0x100 || m.ID == 0x104
		sc = int32(m.LParam >> 16 & 0x1ff)
		if m.WParam == 0x1b && len(recordKeys) == 0 {
			cancelRecording()
			update()
			return true
		}
		if mod := link.SourceModifier(sc); mod != 0 {
			if down {
				recordKeys[sc] = mod
			} else {
				delete(recordKeys, sc)
			}
			return true
		}
		if !down || m.LParam&(1<<30) != 0 {
			return true
		}
	default:
		return false
	}
	var mods uint8
	for _, mod := range recordKeys {
		mods |= mod
	}
	key := switchKey{true, sc, mods}
	if key.valid() {
		cancelRecording()
		options.Hot = key
		commit()
	}
	return true
}

// A physical main key belongs to its original destination until key-up,
// even if a modifier is released first or the user changes the binding.
type switchState struct {
	held     [517]bool
	consumed int32
	pending  time.Time
}

func (s *switchState) modifiers() uint8 {
	var mods uint8
	for _, sc := range modifierScan {
		if s.held[sc] {
			mods |= link.SourceModifier(sc)
		}
	}
	return mods
}
func (s *switchState) input(k switchKey, sc int32, down, remote, learn bool) (eat, toggle bool) {
	if sc <= 0 || sc >= int32(len(s.held)) {
		return false, false
	}
	was := s.held[sc]
	s.held[sc] = down
	if s.consumed == sc {
		if !down {
			s.consumed = 0
		}
		return true, false
	}
	if !down || was {
		return false, false
	}
	s.pending = time.Time{}
	if learn || s.consumed != 0 || !k.matches(sc, s.modifiers()) {
		return false, false
	}
	s.consumed = sc
	// Windows has already seen the modifiers. Let their up events reach
	// Windows before entering the Mac to avoid a stuck Ctrl/Alt/Win/Shift.
	if !remote && k.Mods != 0 {
		s.pending = time.Now().Add(3 * time.Second)
		return true, false
	}
	return true, true
}
func (s *switchState) ready(now time.Time) bool {
	if s.pending.IsZero() {
		return false
	}
	if now.After(s.pending) {
		s.pending = time.Time{}
		return false
	}
	if s.modifiers() != 0 {
		return false
	}
	s.pending = time.Time{}
	return true
}
func (c *capture) switchInput(sc int32, down bool) bool {
	if !c.remote {
		if pref := published.Load(); pref != nil {
			c.Hot = pref.Hot
		}
	}
	eat, toggle := c.switches.input(c.Hot, sc, down, c.remote, learning.Load())
	if toggle {
		if c.remote {
			c.leave(-1)
		} else {
			c.enter()
		}
	}
	return eat
}
