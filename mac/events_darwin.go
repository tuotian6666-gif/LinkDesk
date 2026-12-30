package main

import (
	"github.com/ebitengine/purego"
	"time"
)

type point struct{ X, Y float64 }
type rect struct{ X, Y, W, H float64 }

var (
	trusted       func() bool
	requestAccess func() bool
	mainDisplay   func() uint32
	bounds        func(uint32) rect
	sourceCreate  func(int32) uintptr
	mouseEvent    func(uintptr, uint32, point, uint32) uintptr
	keyEvent      func(uintptr, uint16, bool) uintptr
	scrollEvent   func(uintptr, uint32, uint32, int32, int32, int32) uintptr
	setInteger    func(uintptr, uint32, int64)
	setFlags      func(uintptr, uint64)
	post          func(uint32, uintptr)
	release       func(uintptr)
)

func load(name string) uintptr {
	h, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	return h
}
func bind() {
	load("AppKit")
	cg := load("CoreGraphics")
	purego.RegisterLibFunc(&trusted, load("ApplicationServices"), "AXIsProcessTrusted")
	// The Accessibility preferences pane also permits manual registration.
	if symbol, err := purego.Dlsym(cg, "CGRequestPostEventAccess"); err == nil {
		purego.RegisterFunc(&requestAccess, symbol)
	}
	purego.RegisterLibFunc(&release, load("CoreFoundation"), "CFRelease")
	purego.RegisterLibFunc(&mainDisplay, cg, "CGMainDisplayID")
	purego.RegisterLibFunc(&bounds, cg, "CGDisplayBounds")
	purego.RegisterLibFunc(&sourceCreate, cg, "CGEventSourceCreate")
	purego.RegisterLibFunc(&mouseEvent, cg, "CGEventCreateMouseEvent")
	purego.RegisterLibFunc(&keyEvent, cg, "CGEventCreateKeyboardEvent")
	purego.RegisterLibFunc(&scrollEvent, cg, "CGEventCreateScrollWheelEvent2")
	purego.RegisterLibFunc(&setInteger, cg, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&setFlags, cg, "CGEventSetFlags")
	purego.RegisterLibFunc(&post, cg, "CGEventPost")
}

type quartz struct {
	src        uintptr
	p          point
	pressed    [5]bool
	mod        [128]bool
	lastTime   time.Time
	lastPos    point
	lastButton int32
	clickCount int64
	clicks     [5]int64
	notify     func(bool)
}

func (q *quartz) Size() (int32, int32) {
	d := bounds(mainDisplay())
	return int32(d.W), int32(d.H)
}
func (q *quartz) resetState() {
	q.pressed = [5]bool{}
	q.mod = [128]bool{}
	q.lastTime = time.Time{}
	q.lastButton = 0
	q.clickCount = 0
	q.clicks = [5]int64{}
}
func (q *quartz) Active(v bool) {
	// 每次进入或离开 Mac 都彻底清空残留修饰键（特别是 Control 键会触发右键菜单）和鼠标按下状态
	q.resetState()
	q.notify(v)
}
func (q *quartz) send(ev uintptr) {
	if ev == 0 {
		return
	}
	var flags uint64
	if q.mod[56] || q.mod[60] {
		flags |= 1 << 17
	}
	if q.mod[59] || q.mod[62] {
		flags |= 1 << 18
	}
	if q.mod[58] || q.mod[61] {
		flags |= 1 << 19
	}
	if q.mod[54] || q.mod[55] {
		flags |= 1 << 20
	}
	setFlags(ev, flags)
	post(0, ev)
	release(ev)
}
func (q *quartz) Move(x, y, dx, dy int32) {
	q.p = point{float64(x), float64(y)}
	var btn uint32
	kind := uint32(5)
	for i, p := range q.pressed {
		if p {
			btn = uint32(i)
			kind = []uint32{6, 7, 27, 27, 27}[i]
			break
		}
	}
	e := mouseEvent(q.src, kind, q.p, btn)
	if e == 0 {
		return
	}
	setInteger(e, 4, int64(dx))
	setInteger(e, 5, int64(dy))
	if kind != 5 {
		setInteger(e, 1, q.clicks[btn])
	}
	q.send(e)
}
func (q *quartz) Click(btn int32, down bool) {
	t := []uint32{1, 3, 25, 25, 25}[btn]
	q.pressed[btn] = down
	if down {
		dx, dy := q.p.X-q.lastPos.X, q.p.Y-q.lastPos.Y
		if time.Since(q.lastTime) < 450*time.Millisecond && btn == q.lastButton && dx*dx+dy*dy <= 25 {
			q.clickCount++
		} else {
			q.clickCount = 1
		}
		q.lastTime = time.Now()
		q.lastButton, q.lastPos = btn, q.p
		q.clicks[btn] = q.clickCount
	} else {
		t++
	}
	e := mouseEvent(q.src, t, q.p, uint32(btn))
	if e == 0 {
		return
	}
	setInteger(e, 1, q.clicks[btn])
	setInteger(e, 3, int64(btn))
	q.send(e)
}
func (q *quartz) Wheel(x, y int32) {
	// Positive horizontal Windows deltas go right, Quartz deltas go left.
	pixels := func(v int32) int32 {
		if v == 0 {
			return 0
		}
		if v > 0 {
			return max(1, v*48/120)
		}
		return min(-1, v*48/120)
	}
	q.send(scrollEvent(q.src, 0, 2, pixels(y), -pixels(x), 0))
}
func (q *quartz) Type(key int32, down, repeat bool) {
	q.mod[key] = down
	if repeat && key >= 54 && key <= 62 {
		return
	}
	e := keyEvent(q.src, uint16(key), down)
	if e == 0 {
		return
	}
	if repeat {
		setInteger(e, 8, 1)
	}
	q.send(e)
}
