package main

import (
	"linkdesk/link"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// A narrow OLE COPY target is only present during a left-button drag at
// the configured, externally facing overlap. Text/window drags have no HDROP.
var ole = syscall.NewLazyDLL("ole32.dll")
var edgeWindow, edgeBadge uintptr
var edgeCount atomic.Int32
var edgeLive, edgeReleased, edgeReceiving atomic.Bool
var edgePaths []string
var edgeSince time.Time
var edgeLast rect
var edgeSource struct{ table *[7]uintptr }
var edgeMethods [7]uintptr

type dataObject struct{ vt *[4]uintptr }
type formatEtc struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}
type storageMedium struct {
	kind            uint32
	handle, release uintptr
}

func queryEdge(self uintptr, iid *syscall.GUID, out *uintptr) uintptr {
	if out == nil || iid == nil {
		return 0x80004003
	}
	*out = 0
	g := syscall.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	if *iid != g {
		g.Data1 = 0x122
		if *iid != g {
			return 0x80004002
		}
	}
	*out = self
	return 0
}
func edgeData(obj *dataObject) []string {
	if obj == nil || obj.vt == nil {
		return nil
	}
	format := formatEtc{format: 15, aspect: 1, index: -1, medium: 1}
	var medium storageMedium
	hr, _, _ := syscall.SyscallN(obj.vt[3], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
	if int32(hr) < 0 {
		return nil
	}
	defer call(ole, "ReleaseStgMedium", uintptr(unsafe.Pointer(&medium)))
	if medium.kind != 1 || medium.handle == 0 {
		return nil
	}
	return dropPaths(medium.handle)
}
func edgeEnter(_ uintptr, obj *dataObject, keys, pos uintptr, effect *uint32) uintptr {
	if transfers == nil || keys&1 == 0 || *effect&1 == 0 || transfers.Status().Active() {
		*effect = 0
		return 0
	}
	if !edgeLive.Load() {
		edgePaths = edgeData(obj)
	}
	return edgeOver(0, keys, pos, effect)
}
func edgeOver(_, keys, _ uintptr, effect *uint32) uintptr {
	if len(edgePaths) == 0 || transfers == nil || keys&1 == 0 {
		*effect = 0
		return 0
	}
	*effect &= 1
	return 0
}
func edgeLeave(_ uintptr) uintptr {
	edgePaths = nil
	edgeLive.Store(false)
	edgeSince = time.Time{}
	return 0
}
func edgeDrop(_ uintptr, obj *dataObject, _, _ uintptr, effect *uint32) uintptr {
	accepted := false
	if transfers != nil && *effect&1 != 0 && edgeLive.Load() && edgeReleased.Load() && len(edgePaths) > 0 {
		accepted = transfers.DropDesktop(edgePaths)
	}
	*effect = uint32(flag(accepted))
	resetEdge()
	return 0
}
func setupEdge() {
	ref := syscall.NewCallback(func(uintptr) uintptr { return 1 })
	edgeMethods = [7]uintptr{syscall.NewCallback(queryEdge), ref, ref, syscall.NewCallback(edgeEnter), syscall.NewCallback(edgeOver), syscall.NewCallback(edgeLeave), syscall.NewCallback(edgeDrop)}
	edgeSource.table = &edgeMethods
	const popup = 0x80000000
	edgeWindow = ui("CreateWindowExW", 0x08080088, uintptr(unsafe.Pointer(str("STATIC"))), 0, popup|4, 0, 0, 1, 1, 0, 0, instance, 0)
	if edgeWindow == 0 {
		return
	}
	ui("SetLayeredWindowAttributes", edgeWindow, 0, 24, 2)
	if int32(call(ole, "RegisterDragDrop", edgeWindow, uintptr(unsafe.Pointer(&edgeSource)))) < 0 {
		ui("DestroyWindow", edgeWindow)
		edgeWindow = 0
		return
	}
	edgeBadge = ui("CreateWindowExW", 0x080800a8, uintptr(unsafe.Pointer(str("STATIC"))), uintptr(unsafe.Pointer(str("  松开复制到桌面   ·   Esc 取消  "))), popup|0x201, 0, 0, xy(232), xy(36), 0, 0, instance, 0)
	send(edgeBadge, 0x30, font(-13), 1)
	ui("SetLayeredWindowAttributes", edgeBadge, 0, 242, 2)
}
func destroyEdge() {
	if edgeWindow != 0 {
		call(ole, "RevokeDragDrop", edgeWindow)
		ui("DestroyWindow", edgeWindow)
		edgeWindow = 0
	}
	if edgeBadge != 0 {
		ui("DestroyWindow", edgeBadge)
		edgeBadge = 0
	}
}
func resetEdge() {
	edgeCount.Store(0)
	edgeLive.Store(false)
	edgeReleased.Store(false)
	edgePaths = nil
	edgeSince = time.Time{}
	edgeLast = rect{}
	if edgeWindow != 0 {
		ui("ShowWindow", edgeWindow, 0)
		ui("SetLayeredWindowAttributes", edgeWindow, 0, 24, 2)
	}
}
func edgeBand(l link.Layout, p point, m rect) (rect, bool) {
	away, next, ok := edgeInfo(l, p, m)
	if !ok || away < 0 || away > 64 || ui("MonitorFromPoint", next.pack(), 0) != 0 {
		return rect{}, false
	}
	r := m
	thickness := int32(max(6, px(6)))
	switch l.Side {
	case link.Right:
		r.Left = r.Right - thickness
	case link.Left:
		r.Right = r.Left + thickness
	case link.Above:
		r.Bottom = r.Top + thickness
	case link.Below:
		r.Top = r.Bottom - thickness
	}
	return r, true
}
func placeEdge(r rect) {
	if r == edgeLast {
		return
	}
	edgeLast = r
	ui("SetWindowPos", edgeWindow, ^uintptr(0), uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x50)
}
func tickEdge() {
	if edgeWindow == 0 {
		return
	}
	if edgeReceiving.Load() {
		p := cursor()
		m := monitor(p)
		x, y := min(p.X+18, m.Right-int32(px(236))), min(p.Y+22, m.Bottom-int32(px(40)))
		ui("SetWindowPos", edgeBadge, ^uintptr(0), uintptr(x), uintptr(y), xy(232), xy(36), 0x50)
	} else if ui("IsWindowVisible", edgeBadge) != 0 {
		ui("ShowWindow", edgeBadge, 0)
	}
	if edgeLive.Load() {
		if time.Since(edgeSince) > 2*time.Minute || edgeReleased.Load() && time.Since(edgeSince) > time.Second && ui("GetAsyncKeyState", 1)&0x8000 == 0 {
			if edgeReleased.Load() && !releaseAt.IsZero() && time.Since(releaseAt) > time.Second || time.Since(edgeSince) > 2*time.Minute {
				resetEdge()
			}
			if releaseAt.IsZero() {
				releaseAt = time.Now()
			}
		}
		return
	}
	if transfers == nil || stage != online || remote || !options.Edge || dragging || transfers.Status().Active() || ui("GetAsyncKeyState", 1)&0x8000 == 0 {
		if edgeLast != (rect{}) {
			resetEdge()
		}
		return
	}
	p := cursor()
	m := monitor(p)
	r, ok := edgeBand(options.Layout, p, m)
	if !ok {
		resetEdge()
		return
	}
	placeEdge(r)
	away, _, _ := edgeInfo(options.Layout, p, m)
	if away > 1 || len(edgePaths) == 0 {
		edgeSince = time.Time{}
		return
	}
	if edgeSince.IsZero() {
		edgeSince = time.Now()
		return
	}
	if time.Since(edgeSince) < 90*time.Millisecond {
		return
	}
	// Keep the same OLE target under the recentered Windows pointer until
	// Explorer finishes its own DoDragDrop loop on the real left-button up.
	releaseAt = time.Time{}
	edgeReleased.Store(false)
	edgeLive.Store(true)
	placeEdge(m)
	ui("SetLayeredWindowAttributes", edgeWindow, 0, 1, 2)
	edgeCount.Store(int32(len(edgePaths)))
}

var releaseAt time.Time

func (c *capture) endExport(ok bool) {
	c.exporting = false
	edgeReleased.Store(ok)
	if !ok {
		edgeLive.Store(false)
	}
	c.send(link.DragEnd, 0, int32(flag(ok)))
}
func (c *capture) startImport(m link.Frame) {
	if !c.remote || !c.Edge || !c.buttons[0] || c.exporting || c.importToken != 0 {
		c.send(link.DragEnd, m.X, 0)
		return
	}
	c.importToken = m.X
	edgeReceiving.Store(true)
	c.leave(m.Y)
}
func (c *capture) endImport(ok bool) {
	c.send(link.DragEnd, c.importToken, int32(flag(ok)))
	c.importToken = 0
	edgeReceiving.Store(false)
}
