package main

import (
	"linkdesk/link"
	"time"
)

var modifierVK = [...]uint32{0xa2, 0xa3, 0xa4, 0xa5, 0xa0, 0xa1, 0x5b, 0x5c}
var modifierScan = [...]int32{0x1d, 0x11d, 0x38, 0x138, 0x2a, 0x36, 0x15b, 0x15c}

// Suppressed modifiers may never reach GetAsyncKeyState. Track physical
// transitions before recording, dragging, ordinary switching or mapping.
func (c *capture) emergency(sc int32, vk uint32, down bool) bool {
	for i, code := range modifierScan {
		if sc == code || vk == modifierVK[i] {
			c.emergencyMods[i] = down
			return false
		}
	}
	if !down || sc != 0x58 && vk != 0x7b {
		return false
	}
	return link.Emergency(0x58, c.physicalModifiers())
}
func (c *capture) physicalModifiers() uint8 {
	var mods uint8
	for i, pressed := range c.emergencyMods {
		if pressed {
			mods |= 1 << (i / 2)
		}
	}
	return mods
}

// Never call leave, send or notify here. The peer, socket writer and UI
// thread can all be stalled. Subsequent hook callbacks pass through locally.
func (c *capture) abort() {
	wasRemote := c.remote
	c.aborted, c.remote, c.armed = true, false, false
	c.start = time.Time{}
	c.shot, c.snipUntil = noShot, time.Time{}
	c.keys, c.buttons = [256]bool{}, [5]bool{}
	c.mapper.Reset()
	c.switches = switchState{}
	c.emergencyMods = [8]bool{}
	c.exporting, c.importToken = false, 0
	edgeLive.Store(false)
	edgeCount.Store(0)
	edgeReleased.Store(false)
	edgeReceiving.Store(false)
	c.cancel()
	if wasRemote {
		c.restore(c.returnPoint(-1))
	}
}
