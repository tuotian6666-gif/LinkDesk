package main

import (
	"context"
	"linkdesk/link"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

// Invoke the routing callbacks directly. No global hooks, keystroke
// injection, cursor movement or clipboard access in these tests.
func testCapture(t *testing.T) (*capture, chan link.Frame, context.Context, *point) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	q := make(chan link.Frame, 64)
	pos := new(point)
	c := &capture{settings: defaults(), remote: true, output: q, cancel: cancel,
		m: rect{-1920, -1080, 0, 0}, from: point{-770, -340},
		restore: func(p point) { *pos = p }, notify: func(bool, point) {}}
	old := current
	current = c
	t.Cleanup(func() { current = old; cancel() })
	return c, q, ctx, pos
}
func physical(vk, sc uint32, down bool) uintptr {
	k := keyData{Virtual: vk, Scan: sc & 255, Flags: sc >> 8}
	if !down {
		k.Flags |= 0x80
	}
	return keyHook(0, 0x100, &k)
}
func TestEmergencyLocalNoPeerOrQueue(t *testing.T) {
	for _, mode := range []string{"disabled", "rebound", "record", "export", "import", "local"} {
		t.Run(mode, func(t *testing.T) {
			c, q, ctx, pos := testCapture(t)
			c.Hot.Enabled = false
			c.Edge = false
			c.keys['W'], c.buttons[0] = true, true
			c.switches.pending = time.Now().Add(time.Second)
			c.notify = func(bool, point) { t.Fatal("emergency waited for UI") }
			switch mode {
			case "record":
				learning.Store(true)
				defer learning.Store(false)
			case "rebound":
				c.Hot = switchKey{true, 0x43, link.Control}
			case "export":
				c.exporting = true
				edgeLive.Store(true)
				edgeReleased.Store(true)
			case "import":
				c.importToken = 4
				c.remote = false
				edgeReceiving.Store(true)
			case "local":
				c.remote = false
			}
			remote := c.remote
			physical(0xa3, 0x11d, true)
			physical(0xa5, 0x138, true)
			physical(0xa1, 0x36, true)
			if ctx.Err() != nil {
				t.Fatal("too early")
			}
			for len(q) < cap(q) {
				q <- link.Frame{Kind: link.Ping}
			}
			if physical(0x7b, 0x58, true) != 1 || ctx.Err() == nil || c.remote || !c.aborted {
				t.Fatal("not released")
			}
			if remote && *pos != c.from || !remote && *pos != (point{}) {
				t.Fatal("cursor", *pos)
			}
			if c.keys != [256]bool{} || c.buttons != [5]bool{} || c.switches != (switchState{}) || c.importToken != 0 || c.exporting || edgeLive.Load() || edgeReleased.Load() || edgeReceiving.Load() {
				t.Fatal("stale input")
			}
			if physical('W', 0x11, true) == 1 || mouseHook(0, 0x201, &mouseData{}) == 1 {
				t.Fatal("still intercepting")
			}
		})
	}
}
func TestEmergencyExactPhysicalChord(t *testing.T) {
	c, _, ctx, _ := testCapture(t)
	physical(0xa2, 0x1d, true)
	physical(0xa4, 0x38, true)
	physical(0xa0, 0x2a, true)
	keyHook(0, 0x100, &keyData{Virtual: 0x7b, Scan: 0x58, Flags: 0x10})
	physical(0x5b, 0x15b, true)
	physical(0x7b, 0x58, true)
	physical(0x7b, 0x58, false)
	physical(0x5b, 0x15b, false)
	physical(0xa0, 0x2a, false)
	physical(0x7b, 0x58, true)
	physical(0x7b, 0x58, false)
	if c.aborted || !c.remote || ctx.Err() != nil {
		t.Fatal("nonmatching input aborted")
	}
	physical(0xa0, 0x2a, true)
	physical(0x7b, 0x58, true)
	if ctx.Err() == nil {
		t.Fatal("left modifiers failed")
	}
}
func TestReservedBindingsMigration(t *testing.T) {
	p := filepath.Join(t.TempDir(), "prefs.json")
	s := defaults()
	s.Side = link.Left
	s.Hot = switchKey{true, 0x58, 7}
	s.Rules = []link.Rule{{From: 0x58, Mods: 7, To: 1}, {From: 0x1e, To: 0}}
	if s.Hot.valid() || s.Rules[0].Valid() || writeConfig(p, s) != nil {
		t.Fatal("reserved")
	}
	v, e := readConfig(p)
	if e != nil || v.Side != link.Left || v.Hot != defaultSwitch() || len(v.Rules) != 1 || v.Rules[0] != s.Rules[1] {
		t.Fatal("lost other preferences", v, e)
	}
}
func TestLocalReturnAllSidesWithoutReply(t *testing.T) {
	for _, item := range []struct{ side, dx, dy int32 }{
		{link.Right, -38, 0}, {link.Left, 38, 0}, {link.Above, 0, 38}, {link.Below, 0, -38},
	} {
		c, q, ctx, pos := testCapture(t)
		c.Layout = link.Layout{Side: item.side, Offset: 25}
		c.guard.start(link.Display{Width: 1440, Height: 900}, c.Layout, 5000)
		c.motion(item.dx, item.dy, time.Now())
		if c.remote || ctx.Err() != nil || len(q) != 1 || (<-q).Kind != link.Leave || time.Until(c.rearmAt) <= 0 {
			t.Fatal(item, *pos)
		}
		want := c.returnPoint(7500)
		if abs32(pos.X-want.X) > 2 || abs32(pos.Y-want.Y) > 2 {
			t.Fatal(item, *pos, want)
		}
		c.checkEdge(c.from, c.m)
		if c.armed {
			t.Fatal("immediate bounce")
		}
	}
}
func abs32(a int32) int32 { return max(a, -a) }
func TestReturnSustainedPushAndDragGuard(t *testing.T) {
	for _, mode := range []string{"key", "button", "outside", "disabled", "export", "legacy"} {
		c, _, _, _ := testCapture(t)
		d := link.Display{Width: 1440, Height: 900}
		switch mode {
		case "key":
			c.keys[0xa4] = true
		case "button":
			c.buttons[0] = true
		case "outside":
			c.Offset = 70
		case "disabled":
			c.Edge = false
		case "export":
			c.exporting = true
		case "legacy":
			d = link.Display{}
		}
		c.guard.start(d, c.Layout, 5000)
		start := time.Now()
		for i := range 6 {
			if !c.remote {
				t.Fatal("short push forced return", mode)
			}
			c.motion(-42, 0, start.Add(time.Duration(i)*100*time.Millisecond))
		}
		wantRemote := mode == "disabled" || mode == "export" || mode == "legacy"
		if c.remote != wantRemote {
			t.Fatal(mode, c.remote)
		}
	}
}
func TestSilentPeerFailsOpen(t *testing.T) {
	c, _, ctx, pos := testCapture(t)
	c.heartbeat = &peerHeartbeat{}
	c.entered = time.Now().Add(-2 * time.Second)
	c.heartbeat.mark()
	if !c.checkPeer(time.Now()) {
		t.Fatal("healthy peer")
	}
	// Brief 1.2s Wi-Fi/Tailscale jitter should not drop the connection.
	if !c.checkPeer(time.Now().Add(1200 * time.Millisecond)) {
		t.Fatal("brief jitter should not disconnect")
	}
	c.motion(2, 1, time.Now().Add(3600*time.Millisecond))
	if !c.timedOut || ctx.Err() == nil || *pos != c.from || c.remote {
		t.Fatal("stuck after missing heartbeats")
	}
}
func TestAltWAfterReturnMissingKeyUp(t *testing.T) {
	for _, lost := range []bool{true, false} {
		c, q, _, _ := testCapture(t)
		physical(0xa4, 0x38, true)
		physical('W', 0x11, true)
		c.leave(-1)
		if !lost {
			physical('W', 0x11, false)
			physical(0xa4, 0x38, false)
		}
		n := len(q)
		if physical(0xa4, 0x38, true) == 1 || physical('W', 0x11, true) == 1 || physical('W', 0x11, false) == 1 || physical(0xa4, 0x38, false) == 1 || len(q) != n {
			t.Fatal("local Alt+W intercepted", lost)
		}
		if c.snipUntil.Before(time.Now()) {
			t.Fatal("selection not protected")
		}
		mouseHook(0, 0x202, &mouseData{})
		if !c.snipUntil.IsZero() {
			t.Fatal("still in selection mode")
		}
	}
}
func TestLocalScreenshotRouting(t *testing.T) {
	if unsafe.Sizeof(localKey{}) != 40 {
		t.Fatal("INPUT layout")
	}
	for _, mode := range []screenshotMode{snip, printDesktop, printWindow, printKey} {
		c, q, ctx, _ := testCapture(t)
		if mode == snip || mode == printDesktop {
			physical(0x5b, 0x15b, true)
		}
		if mode == printWindow {
			physical(0xa4, 0x38, true)
		}
		if mode == snip {
			physical(0xa0, 0x2a, true)
			physical('S', 0x1f, true)
		} else {
			physical(0x2c, 0x137, true)
		}
		if c.remote || ctx.Err() != nil || mode != printKey && c.shot != mode {
			t.Fatal(mode)
		}
		for len(q) > 0 {
			f := <-q
			if f.Kind == link.Key && f.X == 1 {
				t.Fatal("sent S to Mac")
			}
		}
		keys := shotKeys(c.shot)
		if mode != printKey && len(keys) < 4 {
			t.Fatal("missing local chord")
		}
		for i := 0; i < len(keys)/2; i++ {
			up := keys[len(keys)-1-i]
			if keys[i].VK != up.VK || keys[i].Flags|2 != up.Flags {
				t.Fatal("unbalanced key sequence")
			}
		}
	}
}
