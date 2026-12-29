package main

import (
	"time"
	"unsafe"
)

// Track excursions instead of counting raw changes in velocity. Small
// reversals and one-way movement should not trigger the locator.
type shakeAxis struct {
	extreme, direction int32
	turns              [4]time.Time
}

func (a *shakeAxis) move(n, threshold int32, now time.Time) bool {
	delta := n - a.extreme
	if a.direction*delta > 0 {
		a.extreme = n
		return false
	}
	if delta > -threshold && delta < threshold {
		return false
	}
	a.direction = 1
	if delta < 0 {
		a.direction = -1
	}
	a.extreme = n
	copy(a.turns[:], a.turns[1:])
	a.turns[3] = now
	return !a.turns[0].IsZero() && now.Sub(a.turns[0]) <= 600*time.Millisecond
}

type gesture struct {
	x, y               shakeAxis
	last, start, until time.Time
}

func (g *gesture) sample(p point, now time.Time, threshold int32) float64 {
	if g.last.IsZero() || now.Sub(g.last) > 230*time.Millisecond {
		g.x = shakeAxis{extreme: p.X}
		g.y = shakeAxis{extreme: p.Y}
	}
	g.last = now
	h, v := g.x.move(p.X, threshold, now), g.y.move(p.Y, threshold, now)
	if h || v {
		if !now.Before(g.until) {
			g.start = now
		}
		g.until = now.Add(870 * time.Millisecond)
	}
	if !now.Before(g.until) {
		return 1
	}
	f := min(1.0, float64(now.Sub(g.start))/float64(120*time.Millisecond), float64(g.until.Sub(now))/float64(220*time.Millisecond))
	return 1 + 2.2*f*f*(3-2*f)
}

type cursorInfo struct {
	Size, Flags uint32
	Handle      uintptr
	Pos         point
}
type iconInfo struct {
	IsIcon, HotX, HotY uint32
	Mask, Color        uintptr
}
type iconBitmap struct {
	Kind, W, H, Stride int32
	Planes, Bits       uint16
	Data               uintptr
}
type cursorLayer struct {
	window, handle     uintptr
	dim, hot, position point
}

var shake gesture
var locator cursorLayer

func configureLocator() {
	ui("KillTimer", mainWindow, 47)
	hideLocator()
	if options.Shake {
		ui("SetTimer", mainWindow, 47, 16, 0)
	}
}
func hideLocator() {
	shake = gesture{}
	locator.close()
}
func (l *cursorLayer) close() {
	if l.window != 0 {
		ui("DestroyWindow", l.window)
		*l = cursorLayer{}
	}
}
func tickLocator() {
	if !options.Shake || remote || updating {
		hideLocator()
		return
	}
	var ci cursorInfo
	ci.Size = uint32(unsafe.Sizeof(ci))
	if ui("GetCursorInfo", uintptr(unsafe.Pointer(&ci))) == 0 || ci.Flags != 1 || ci.Handle == 0 {
		hideLocator()
		return
	}
	for _, vk := range []uintptr{1, 2, 4} {
		if ui("GetAsyncKeyState", vk)&0x8000 != 0 {
			hideLocator()
			return
		}
	}
	scale := shake.sample(ci.Pos, time.Now(), int32(max(42, px(38))))
	if scale <= 1 || !locator.show(ci, scale, true) {
		locator.close()
	}
}

// Use the current system cursor and its real hotspot. This layered popup
// cannot take focus or mouse input and does not replace any system cursor.
func (l *cursorLayer) show(ci cursorInfo, scale float64, visible bool) bool {
	if l.window == 0 {
		const layerStyle = 0x80000 | 0x20 | 0x80 | 0x8 | 0x08000000
		l.window = ui("CreateWindowExW", layerStyle, uintptr(unsafe.Pointer(str("STATIC"))), 0, 0x80000000, 0, 0, 1, 1, 0, 0, instance, 0)
		if l.window == 0 {
			return false
		}
	}
	var ii iconInfo
	if ui("GetIconInfo", ci.Handle, uintptr(unsafe.Pointer(&ii))) == 0 {
		return false
	}
	if ii.Color != 0 {
		defer draw("DeleteObject", ii.Color)
	}
	if ii.Mask != 0 {
		defer draw("DeleteObject", ii.Mask)
	}
	var bm iconBitmap
	obj := ii.Color
	if obj == 0 {
		obj = ii.Mask
	}
	if draw("GetObjectW", obj, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))) == 0 {
		return false
	}
	if ii.Color == 0 {
		bm.H /= 2
	}
	if bm.W <= 0 || bm.H <= 0 || bm.W > 512 || bm.H > 512 {
		return false
	}
	scale = min(scale, 512/float64(max(bm.W, bm.H)))
	scaled := func(n int32) int32 { return int32(float64(n)*scale + 0.5) }
	dim := point{scaled(bm.W), scaled(bm.H)}
	hot := point{scaled(int32(ii.HotX)), scaled(int32(ii.HotY))}
	pos := point{ci.Pos.X - hot.X, ci.Pos.Y - hot.Y}
	if l.handle != ci.Handle || l.dim != dim {
		if !drawCursorLayer(l.window, ci.Handle, pos, dim) {
			return false
		}
		l.handle, l.dim, l.hot = ci.Handle, dim, hot
	} else if pos != l.position {
		if ui("SetWindowPos", l.window, ^uintptr(0), uintptr(pos.X), uintptr(pos.Y), 0, 0, 0x11) == 0 {
			return false
		}
	}
	l.position = pos
	if visible && ui("IsWindowVisible", l.window) == 0 {
		ui("ShowWindow", l.window, 4)
	}
	return true
}

func drawCursorLayer(window, handle uintptr, pos, dim point) bool {
	dc := draw("CreateCompatibleDC", 0)
	if dc == 0 {
		return false
	}
	defer draw("DeleteDC", dc)
	// Draw over black and white to recover alpha for both classic AND/XOR
	// cursors and modern antialiased pointers with translucent shadows.
	bmi := bitmap{Size: 40, Width: dim.X, Height: -2 * dim.Y, Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	b := draw("CreateDIBSection", dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if b == 0 || bits == nil {
		return false
	}
	defer draw("DeleteObject", b)
	prev := draw("SelectObject", dc, b)
	defer draw("SelectObject", dc, prev)
	n := int(dim.X * dim.Y)
	pixels := unsafe.Slice((*uint32)(bits), 2*n)
	for i := range n {
		pixels[i] = 0
		pixels[n+i] = 0xffffff
	}
	for _, y := range []uintptr{0, uintptr(dim.Y)} {
		if ui("DrawIconEx", dc, 0, y, handle, uintptr(dim.X), uintptr(dim.Y), 0, 0, 3) == 0 {
			return false
		}
	}
	draw("GdiFlush")
	for i := range n {
		black, white := pixels[i], pixels[n+i]
		alpha := uint32(255 - max(0, int(white&255)-int(black&255)))
		pixels[i] = (black & 0xffffff) | (alpha << 24)
	}
	var zero point
	blend := [4]byte{0, 0, 255, 1}
	return ui("UpdateLayeredWindow", window, 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&dim)), dc, uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&blend)), 2) != 0
}
