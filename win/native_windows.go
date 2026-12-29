package main

import (
	"sync"
	"syscall"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var kernel = syscall.NewLazyDLL("kernel32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var wts = syscall.NewLazyDLL("wtsapi32.dll")

type procID struct {
	dll  *syscall.LazyDLL
	name string
}

var procs sync.Map

func findProc(d *syscall.LazyDLL, name string) *syscall.LazyProc {
	key := procID{d, name}
	if p, ok := procs.Load(key); ok {
		return p.(*syscall.LazyProc)
	}
	p, _ := procs.LoadOrStore(key, d.NewProc(name))
	return p.(*syscall.LazyProc)
}

//go:uintptrescapes
func call(d *syscall.LazyDLL, s string, a ...uintptr) uintptr {
	v, _, _ := findProc(d, s).Call(a...)
	return v
}

//go:uintptrescapes
func ui(s string, a ...uintptr) uintptr { return call(user, s, a...) }

//go:uintptrescapes
func draw(s string, a ...uintptr) uintptr { return call(gdi, s, a...) }
func str(s string) *uint16                { x, _ := syscall.UTF16PtrFromString(s); return x }

//go:uintptrescapes
func send(w, msg, wparam, lparam uintptr) uintptr { return ui("SendMessageW", w, msg, wparam, lparam) }

type point struct{ X, Y int32 }

func (p point) pack() uintptr { return uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32 }

type rect struct{ Left, Top, Right, Bottom int32 }
type message struct {
	Window         uintptr
	ID             uint32
	WParam, LParam uintptr
	Time           uint32
	P              point
	Private        uint32
}
type monitorInfo struct {
	Size       uint32
	Area, Work rect
	Flags      uint32
}

var getPos = user.NewProc("GetCursorPos")
var setPos = user.NewProc("SetCursorPos")
var nextHook = user.NewProc("CallNextHookEx")

func cursor() point {
	var p point
	getPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}
func warp(p point) { setPos.Call(uintptr(p.X), uintptr(p.Y)) }
func monitor(p point) rect {
	var m monitorInfo
	m.Size = uint32(unsafe.Sizeof(m))
	h := ui("MonitorFromPoint", p.pack(), 2)
	ui("GetMonitorInfoW", h, uintptr(unsafe.Pointer(&m)))
	return m.Area
}
func pass(code, w, l uintptr) uintptr {
	v, _, _ := nextHook.Call(0, code, w, l)
	return v
}
