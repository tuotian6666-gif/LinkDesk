package main

import (
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestShakeGesture(t *testing.T) {
	for _, vertical := range []bool{false, true} {
		var g gesture
		now := time.Now()
		p := point{-900, -420}
		g.sample(p, now, 55)
		for i := range 4 {
			delta := int32(135)
			if i%2 == 1 {
				delta = -delta
			}
			if vertical {
				p.Y += delta
			} else {
				p.X += delta
			}
			now = now.Add(85 * time.Millisecond)
			if s := g.sample(p, now, 55); s != 1 {
				t.Fatal("premature", s)
			}
		}
		for _, tc := range []struct {
			ms     int
			lo, hi float64
		}{
			{60, 2, 2.2}, {120, 3.1, 3.3}, {600, 3.1, 3.3}, {760, 2, 2.2}, {900, 1, 1},
		} {
			if s := g.sample(p, now.Add(time.Duration(tc.ms)*time.Millisecond), 55); s < tc.lo || s > tc.hi {
				t.Fatal(tc, s)
			}
		}
	}
}

func TestNormalMotionDoesNotEnlarge(t *testing.T) {
	for _, tc := range []struct {
		path     []int32
		interval int
	}{
		{[]int32{-900, -300, 0, 140, 260, 575, 1000}, 45},
		{[]int32{0, 18, -12, 19, -19, 19, -19, 19}, 16},
		{[]int32{0, 120, 0, 120, 0, 120, 0, 120}, 215},
		{[]int32{0, 200, -100, 200, 205, 210, 290}, 70},
	} {
		var g gesture
		now := time.Now()
		for _, x := range tc.path {
			now = now.Add(time.Duration(tc.interval) * time.Millisecond)
			if g.sample(point{x, 0}, now, 48) != 1 || !g.until.IsZero() {
				t.Fatalf("unexpected trigger %v", tc)
			}
		}
	}
}

func TestHiddenCursorLayer(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var l cursorLayer
	defer l.close()
	for _, id := range []uintptr{32512, 32513, 32649} {
		h := ui("LoadCursorW", 0, id)
		for _, s := range []float64{1.5, 3.2, 3.2, 1.1} {
			p := point{-520, -333}
			if h == 0 || !l.show(cursorInfo{Handle: h, Pos: p}, s, false) {
				t.Fatalf("hidden layer %d x %.1f", id, s)
			}
			var r rect
			if ui("GetWindowRect", l.window, uintptr(unsafe.Pointer(&r))) == 0 || r.Left+l.hot.X != p.X || r.Top+l.hot.Y != p.Y || r.Right-r.Left != l.dim.X {
				t.Fatal("wrong hotspot", r, l)
			}
			style := ui("GetWindowLongW", l.window, ^uintptr(19))
			if style&0x08080020 != 0x08080020 || ui("IsWindowVisible", l.window) != 0 {
				t.Fatal("layer takes input or focus")
			}
		}
	}
	l.close()
	if l.window != 0 {
		t.Fatal("layer survived dismissal")
	}
}
