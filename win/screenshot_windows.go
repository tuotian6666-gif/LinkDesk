package main

import (
	"linkdesk/link"
	"time"
	"unsafe"
)

// Keep system snipping on the PC that owns the keyboard. While controlling
// the Mac the initial modifiers have been suppressed, so passing only S
// through would type a stray letter. Reissue just the fixed local shortcut
// outside the hook. Never read the resulting image or clipboard.
type screenshotMode uint8

const (
	noShot screenshotMode = iota
	snip
	printDesktop
	printWindow
	printKey
)

func screenshotKey(vk uint32, mods uint8) screenshotMode {
	if vk == 'S' && mods == link.Command|link.Shift {
		return snip
	}
	if vk == 0x2c {
		switch mods {
		case 0:
			return printKey
		case link.Command:
			return printDesktop
		case link.Option:
			return printWindow
		}
	}
	return noShot
}

func (c *capture) screenshot(vk uint32, down bool) (bool, bool) {
	if !down {
		return false, false
	}
	if vk == 0x1b {
		c.snipUntil = time.Time{}
	}
	// The user's local capture tool uses Alt+W. Leave the actual chord
	// untouched and suspend edge handoff while selecting a region.
	if !c.remote && vk == 'W' && c.physicalModifiers() == link.Option && !c.Hot.matches(0x11, link.Option) {
		c.snipUntil = time.Now().Add(30 * time.Second)
		c.armed = false
		c.start = time.Time{}
	}
	mode := screenshotKey(vk, c.physicalModifiers())
	if mode == noShot {
		return false, false
	}
	c.start, c.switches.pending = time.Time{}, time.Time{}
	c.armed = false
	if mode == snip || mode == printKey {
		c.snipUntil = time.Now().Add(30 * time.Second)
	}
	if !c.remote {
		return true, c.keys[vk]
	}
	c.leave(-1)
	if mode == printKey {
		return true, false
	}
	c.keys[vk] = true
	c.shot = mode
	if c.thread != 0 {
		ui("PostThreadMessageW", uintptr(c.thread), 0, 0, 0)
	}
	return true, true
}

// INPUT on Windows amd64 is a DWORD, padding, then a 32-byte union.
type localKey struct {
	Kind, Padding    uint32
	VK, Scan         uint16
	Flags, Time, Pad uint32
	Extra, Reserved  uintptr
}

func shotKeys(mode screenshotMode) []localKey {
	var keys []uint16
	switch mode {
	case snip:
		keys = []uint16{0x5b, 0x10, 'S'}
	case printDesktop:
		keys = []uint16{0x5b, 0x2c}
	case printWindow:
		keys = []uint16{0x12, 0x2c}
	default:
		return nil
	}
	events := make([]localKey, 2*len(keys))
	for i, k := range keys {
		f := uint32(0)
		if k == 0x5b || k == 0x2c {
			f = 1
		}
		events[i] = localKey{Kind: 1, VK: k, Flags: f}
		events[len(events)-1-i] = localKey{Kind: 1, VK: k, Flags: f | 2}
	}
	return events
}
func runShot(mode screenshotMode) bool {
	events := shotKeys(mode)
	if len(events) == 0 {
		return false
	}
	sent := int(ui("SendInput", uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0])))
	if sent > 0 && sent < len(events) {
		// Limit recovery to key-ups for modifiers actually posted.
		n := min(sent, len(events)-sent)
		ui("SendInput", uintptr(n), uintptr(unsafe.Pointer(&events[len(events)-n])), unsafe.Sizeof(events[0]))
	}
	return sent == len(events)
}
