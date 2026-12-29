package main

import (
	"context"
	"errors"
	"linkdesk/link"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type mouseData struct {
	P                 point
	Data, Flags, Time uint32
	Extra             uintptr
}
type keyData struct {
	Virtual, Scan, Flags, Time uint32
	Extra                      uintptr
}
type capture struct {
	settings
	prefs            *link.PreferenceSync
	heartbeat        *peerHeartbeat
	guard            returnGuard
	entered, rearmAt time.Time
	timedOut         bool
	thread           uint32
	shot             screenshotMode
	snipUntil        time.Time
	files            *link.Files
	exporting        bool
	importToken      int32
	mapper           link.Mapper
	output           chan<- link.Frame
	cancel           context.CancelFunc
	remote, armed    bool
	aborted          bool
	emergencyMods    [8]bool
	restore          func(point)
	switches         switchState
	localMonitor     rect
	start, lastWarm  time.Time
	m                rect
	from, anchor     point
	keys             [256]bool
	buttons          [5]bool
	notify           func(bool, point)
}

var current *capture // confined to the dedicated, locked message thread
var mouseProc = syscall.NewCallback(mouseHook)
var keyProc = syscall.NewCallback(keyHook)
var keyState = user.NewProc("GetAsyncKeyState")

func (c *capture) send(k byte, x, y int32) {
	select {
	case c.output <- link.Frame{Kind: k, X: x, Y: y}:
	default:
		c.cancel()
	}
}
func (c *capture) enter() {
	c.enterDrag(0)
}
func (c *capture) enterDrag(count int32) {
	if c.remote {
		return
	}
	if s := published.Load(); s != nil {
		c.settings = *s
	}
	// Avoid stealing a drag, a shortcut, or the up event of a locally held key.
	for key := uintptr(1); key <= 254; key++ {
		state, _, _ := keyState.Call(key)
		if state&0x8000 != 0 && !(count > 0 && key == 1) {
			return
		}
	}
	c.from = cursor()
	c.m = monitor(c.from)
	m := c.m
	if m.Right-m.Left < 320 || m.Bottom-m.Top < 240 {
		return
	}
	ratio := c.Along(m.Right-m.Left, m.Bottom-m.Top, c.from.X-m.Left, c.from.Y-m.Top)
	c.anchor = point{(m.Left + m.Right) / 2, m.Top + 105}
	c.remote = true
	c.entered = time.Now()
	c.snipUntil = time.Time{}
	c.start = time.Time{}
	c.mapper.Reset()
	entry := c.Entry(c.Edge, ratio)
	c.guard.start(c.prefs.Display(), c.Layout, entry.Y)
	c.send(entry.Kind, entry.X, entry.Y)
	if count > 0 {
		c.exporting = true
		c.send(link.DragBegin, count, 0)
	}
	warp(c.anchor)
	c.notify(true, c.anchor)
}
func (c *capture) returnPoint(ratio int32) point {
	if ratio >= 0 {
		// The Windows edge faces the entry edge on the Mac. The receiver
		// has already converted the position along that edge to Windows.
		facing := link.Layout{Side: -c.Side}
		x, y := facing.Point(c.m.Right-c.m.Left, c.m.Bottom-c.m.Top, ratio, 28)
		return point{c.m.Left + x, c.m.Top + y}
	}
	p := c.from
	if c.Vertical() {
		p.Y = max(c.m.Top+28, min(p.Y, c.m.Bottom-29))
	} else {
		p.X = max(c.m.Left+28, min(p.X, c.m.Right-29))
	}
	return p
}

func (c *capture) leave(ratio int32) {
	if !c.remote {
		return
	}
	if c.exporting {
		c.endExport(false)
	}
	c.remote = false
	c.mapper.Reset()
	// The peer owns the old down events. Never let a missing remote key-up
	// swallow the next local Alt, W, mouse click or other fresh input.
	c.keys = [256]bool{}
	c.buttons = [5]bool{}
	c.emergencyMods = [8]bool{}
	c.switches = switchState{consumed: c.switches.consumed}
	c.rearmAt = time.Now().Add(320 * time.Millisecond)
	c.send(link.Leave, 0, 0)
	c.armed = false
	c.start = time.Time{}
	c.restore(c.returnPoint(ratio))
	c.notify(false, point{})
}
func edgeInfo(l link.Layout, p point, m rect) (int32, point, bool) {
	next := p
	var away int32
	switch l.Side {
	case link.Right:
		away = m.Right - 1 - p.X
		next.X++
	case link.Left:
		away = p.X - m.Left
		next.X--
	case link.Above:
		away = p.Y - m.Top
		next.Y--
	case link.Below:
		away = m.Bottom - 1 - p.Y
		next.Y++
	}
	_, overlap := l.ToMac(l.Along(m.Right-m.Left, m.Bottom-m.Top, p.X-m.Left, p.Y-m.Top))
	return away, next, overlap
}
func (c *capture) edgeDelay() time.Duration {
	if c.Quick {
		return 24 * time.Millisecond
	}
	return 220 * time.Millisecond
}
func (c *capture) edgeTick() {
	if !c.checkPeer(time.Now()) {
		return
	}
	if c.files != nil {
		select {
		case request := <-c.files.Drags:
			c.startImport(request)
		default:
		}
		if c.exporting && !edgeLive.Load() {
			c.endExport(false)
		}
		if c.importToken != 0 {
			return
		}
	}
	if c.remote {
		return
	}
	if s := published.Load(); s != nil {
		if c.Layout != s.Layout || c.Edge != s.Edge {
			c.armed = false
			c.start = time.Time{}
		}
		c.settings = *s
	}
	if learning.Load() {
		c.start = time.Time{}
		c.switches.pending = time.Time{}
		return
	}
	if c.switches.ready(time.Now()) {
		if c.Hot.Enabled {
			c.enter()
		}
		return
	}
	if !c.Edge || time.Now().Before(c.snipUntil) {
		return
	}
	if c.files != nil {
		if n := edgeCount.Swap(0); n > 0 && edgeLive.Load() {
			c.enterDrag(n)
			if !c.remote {
				edgeLive.Store(false)
			}
			return
		}
	}
	p := cursor()
	c.localMonitor = monitor(p)
	c.checkEdge(p, c.localMonitor)
}

// WM_TIMER is low priority. A stream of mouse moves can delay it, so also
// start/check the dwell on physical motion against the cached monitor.
func (c *capture) movingLocal(p point) {
	m := c.localMonitor
	if !c.Quick {
		return
	}
	if !c.Edge || c.importToken != 0 || learning.Load() || time.Now().Before(c.snipUntil) ||
		p.X < m.Left || p.X >= m.Right || p.Y < m.Top || p.Y >= m.Bottom {
		c.start = time.Time{}
		return
	}
	c.checkEdge(p, m)
}
func (c *capture) checkEdge(p point, m rect) {
	if time.Now().Before(c.rearmAt) {
		return
	}
	away, next, overlap := edgeInfo(c.Layout, p, m)
	if away >= 12 {
		c.armed = true
	}
	// Wake an idle Wi-Fi path before the handoff without sending any input.
	if c.armed && overlap && away <= 160 && time.Since(c.lastWarm) > 350*time.Millisecond {
		c.lastWarm = time.Now()
		c.send(link.Ping, 0, 0)
	}
	if !c.armed || !overlap || away != 0 {
		c.start = time.Time{}
		return
	}
	if c.start.IsZero() {
		if ui("MonitorFromPoint", next.pack(), 0) != 0 {
			return
		}
		c.start = time.Now()
		return
	}
	if time.Since(c.start) >= c.edgeDelay() {
		dist, _, valid := edgeInfo(c.Layout, cursor(), m)
		if dist != 0 || !valid || ui("MonitorFromPoint", next.pack(), 0) != 0 {
			return
		}
		c.armed = false
		c.start = time.Time{}
		c.enter()
	}
}
func keyHook(code, w uintptr, k *keyData) uintptr {
	l := uintptr(unsafe.Pointer(k))
	c := current
	if int32(code) < 0 || c == nil || c.aborted {
		return pass(code, w, l)
	}
	if k.Flags&0x10 != 0 || k.Virtual >= 256 {
		return pass(code, w, l)
	}
	down := k.Flags&0x80 == 0
	sc := int32(k.Scan & 255)
	if k.Flags&1 != 0 {
		sc |= 256
	}
	if c.emergency(sc, k.Virtual, down) {
		c.abort()
		return 1
	}
	if handled, eat := c.screenshot(k.Virtual, down); handled {
		if eat {
			return 1
		}
		return pass(code, w, l)
	}
	if c.importToken != 0 || c.exporting {
		if k.Virtual == 0x1b && down {
			if c.importToken != 0 {
				c.endImport(false)
				return 1
			}
			c.endExport(false)
			return pass(code, w, l)
		}
		if c.exporting {
			return pass(code, w, l)
		}
	}
	if c.switchInput(sc, down) {
		return 1
	}
	if !c.remote {
		if c.keys[k.Virtual] {
			c.keys[k.Virtual] = down
			return 1
		}
		return pass(code, w, l)
	}
	c.keys[k.Virtual] = down
	c.mapper.Input(sc, down, c.Swap, c.Rules, c.send)
	return 1
}
func mouseHook(code, w uintptr, m *mouseData) uintptr {
	l := uintptr(unsafe.Pointer(m))
	c := current
	if int32(code) < 0 || c == nil || c.aborted {
		return pass(code, w, l)
	}
	if m.Flags&1 != 0 {
		return pass(code, w, l)
	}
	if w == 0x202 && c.exporting {
		c.endExport(true)
		// The Windows OLE source must receive its real button-up and COPY.
		return pass(code, w, l)
	}
	if w == 0x202 && c.importToken != 0 {
		c.endImport(true)
		c.buttons[0] = false
		return 1
	}
	btn, pressed := int32(-1), int32(0)
	switch w {
	case 0x201, 0x202:
		btn = 0
	case 0x204, 0x205:
		btn = 1
	case 0x207, 0x208:
		btn = 2
	case 0x20B, 0x20C:
		if m.Data>>16 == 1 {
			btn = 3
		} else {
			btn = 4
		}
	}
	if w == 0x201 || w == 0x204 || w == 0x207 || w == 0x20B {
		pressed = 1
	}
	if btn >= 2 && c.switchInput(link.MouseSource+btn, pressed == 1) {
		return 1
	}
	if !c.remote {
		if w == 0x202 || w == 0x205 {
			c.snipUntil = time.Time{}
		}
		if w == 0x200 {
			c.movingLocal(m.P)
			if c.remote {
				return 1
			}
		}
		if btn >= 0 && c.buttons[btn] {
			c.buttons[btn] = pressed == 1
			return 1
		}
		return pass(code, w, l)
	}
	switch w {
	case 0x200:
		// Suppressing a physical WM_MOUSEMOVE leaves the Windows cursor
		// stationary. Read its actual position in case the OS repositioned it.
		if m.P == c.anchor {
			return 1
		}
		p := cursor()
		dx, dy := m.P.X-p.X, m.P.Y-p.Y
		if dx != 0 || dy != 0 {
			c.motion(dx, dy, time.Now())
		}
	case 0x20A, 0x20E:
		ticks := int32(int16(m.Data >> 16))
		if c.Reverse {
			ticks = -ticks
		}
		if w == 0x20A {
			c.send(link.Scroll, 0, ticks)
		} else {
			c.send(link.Scroll, ticks, 0)
		}
	default:
		if btn >= 0 {
			c.buttons[btn] = pressed == 1
			if btn >= 2 {
				c.mapper.Input(link.MouseSource+btn, pressed == 1, c.Swap, c.Rules, c.send)
			} else {
				c.send(link.Button, btn, pressed)
			}
		}
	}
	return 1
}
func runHooks(ctx context.Context, s settings, out chan<- link.Frame, back <-chan int32, cancel context.CancelFunc, notify func(bool, point), files *link.Files, ready func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	current = &capture{thread: uint32(call(kernel, "GetCurrentThreadId")), settings: s, output: out, cancel: cancel, notify: notify, files: files, restore: func(p point) {
		ui("ShowWindowAsync", overlay, 0)
		warp(p)
	}}
	defer func() { current = nil }()
	mod := call(kernel, "GetModuleHandleW", 0)
	k := ui("SetWindowsHookExW", 13, keyProc, mod, 0)
	if k == 0 {
		return errors.New("无法启用键盘共享")
	}
	defer ui("UnhookWindowsHookEx", k)
	for i, vk := range modifierVK {
		state, _, _ := keyState.Call(uintptr(vk))
		current.emergencyMods[i] = state&0x8000 != 0
	}
	m := ui("SetWindowsHookExW", 14, mouseProc, mod, 0)
	if m == 0 {
		return errors.New("无法启用鼠标共享")
	}
	defer ui("UnhookWindowsHookEx", m)
	timer := ui("SetTimer", 0, 0, 10, 0)
	if timer == 0 {
		return errors.New("无法启动切换计时器")
	}
	defer ui("KillTimer", 0, timer)
	defer current.leave(-1)
	ready()
	var msg message
	for ctx.Err() == nil {
		if int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) <= 0 {
			break
		}
		if ctx.Err() != nil || current.aborted {
			break
		}
		if mode := current.shot; mode != noShot {
			current.shot = noShot
			if !runShot(mode) {
				return errors.New("已返回 Windows。系统未接受截屏快捷键，请在本机重试。")
			}
		}
		select {
		case y := <-back:
			current.leave(y)
		default:
		}
		if msg.ID == 0x113 {
			current.edgeTick()
		} else {
			ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
		}
	}
	if current.timedOut {
		return errors.New("Mac 响应超时，已在本机断开并恢复 Windows 键鼠。")
	}
	if current.aborted {
		return errors.New("已紧急断开共享，键鼠已返回 Windows。重新连接需再次配对。")
	}
	return nil
}
