package main

import (
	"context"
	"fmt"
	"linkdesk/link"
	"slices"
	"strings"
	"unsafe"
)

var (
	scanContext, stopDiscovery       = context.WithCancel(context.Background())
	devices                          []link.Device
	selectedIP                       string
	scanning, manual, settingAddress bool
	misses                           int
	scanMessage                      = "同一局域网"
)

func find() {
	if stage != idle || scanning {
		return
	}
	scanning = true
	update()
	go func() {
		results := findDevices(scanContext)
		if scanContext.Err() != nil {
			return
		}
		queue(func() {
			scanning = false
			if stage == idle && send(deviceBox, 0x157, 0, 0) == 0 {
				applyDevices(results)
			}
			update()
		})
	}()
}
func indexOfDevice(ip string) int {
	for i, d := range devices {
		if ip == d.IP {
			return i
		}
	}
	return -1
}
func selectDevice(idx int) {
	if idx < 0 || idx >= len(devices) {
		selectedIP = ""
		manual = true
		send(deviceBox, 0x14e, 0, 0)
		return
	}
	d := devices[idx]
	selectedIP = d.IP
	manual = false
	setAddress(d.IP)
	send(deviceBox, 0x14e, uintptr(idx+1), 0)
}
func applyDevices(list []link.Device) {
	if len(list) == 0 && len(devices) != 0 && misses == 0 {
		misses++
		scanMessage = "等待设备响应"
		return
	}
	misses = 0
	if len(list) > 0 {
		scanMessage = fmt.Sprintf("已发现 %d 个地址", len(list))
	} else {
		scanMessage = "暂未发现设备"
	}
	if !slices.Equal(devices, list) || send(deviceBox, 0x146, 0, 0) == 0 {
		devices = slices.Clone(list)
		send(deviceBox, 0x14b, 0, 0)
		insertString(deviceBox, 0x143, "手动输入 Mac 地址")
		for _, d := range list {
			insertString(deviceBox, 0x143, d.Label())
		}
	}
	i := indexOfDevice(selectedIP)
	if !manual && len(devices) > 0 {
		if i < 0 && selectedIP == "" {
			i = 0
		}
		if i >= 0 {
			selectDevice(i)
			return
		}
	}
	if !manual && selectedIP != "" {
		setAddress("")
		scanMessage = "选中的 Mac 已离线"
	}
	send(deviceBox, 0x14e, 0, 0)
}
func deviceChanged() {
	i := int(int32(send(deviceBox, 0x147, 0, 0))) - 1
	selectDevice(i)
	if i < 0 {
		ui("SetFocus", edit)
		send(edit, 0xb1, 0, ^uintptr(0))
	}
}
func setAddress(addr string) {
	if address() == addr {
		return
	}
	settingAddress = true
	ui("SetWindowTextW", edit, uintptr(unsafe.Pointer(str(addr))))
	settingAddress = false
}
func addressChanged() {
	if settingAddress || stage != idle {
		return
	}
	selectedIP = ""
	manual = strings.TrimSpace(address()) != ""
	hint = initialHint
	send(deviceBox, 0x14e, 0, 0)
	ui("InvalidateRect", mainWindow, 0, 0)
}
func deviceHint() string {
	if stage == online && remote {
		return "正在控制 Mac，按 F12 可立即返回 Windows。"
	}
	if stage == online {
		if on, ready := sharedBoard.State(); ready {
			return "双向同步新复制的纯文本，最多 64 KiB。复制敏感信息前请先关闭。"
		} else if on {
			return "请在 Mac 上点「开启剪贴板同步」。仅本次连接有效。"
		}
		return connectedHint()
	}
	if stage != idle {
		return hint
	}
	if manual && hint == initialHint && address() != "" {
		return "正在使用手动地址。请与 Mac 窗口中的 IPv4 地址核对。"
	}
	if i := indexOfDevice(selectedIP); i >= 0 && hint == initialHint {
		switch devices[i].Status {
		case link.TailOnline:
			return "Tailscale 已在线。请在这台 Mac 打开邻键 2.1 并核对地址。"
		case link.NeedsAccess:
			return "已发现 Mac，请先在 Mac 的辅助功能设置中允许 LinkDesk。"
		case link.Occupied:
			return "这台 Mac 正在使用中，请先结束另一台电脑的连接。"
		case link.OldVersion:
			return "已发现旧版 Mac。请升级接收端以使用上下排列和错位布局。"
		default:
			return "请核对上方设备名和地址，再点击「连接 MacBook」。"
		}
	}
	if !options.Auto && hint == initialHint {
		return "自动发现已关闭。点击「刷新」查找设备，或手动输入地址。"
	}
	return hint
}

// The Windows display stays centered. Its neighbor snaps to the nearest
// edge, then slides along it in 5 percent increments.
const cx, cy, cardW, cardH, gap = 320, 355, 144, 70, 9

var dragging bool
var grabX, grabY int
var original link.Layout

func center(l link.Layout) (int, int) {
	x, y := cx, cy
	if l.Vertical() {
		x += int(l.Offset) * cardW / 100
		if l.Side == link.Above {
			y -= cardH + gap
		} else {
			y += cardH + gap
		}
	} else {
		y += int(l.Offset) * cardH / 100
		if l.Side == link.Left {
			x -= cardW + gap
		} else {
			x += cardW + gap
		}
	}
	return x, y
}
func snap(x, y int) link.Layout {
	dx, dy := x-cx, y-cy
	l := link.Layout{Side: link.Right}
	v, size := dy, cardH
	if max(dx, -dx)*(cardH+gap) >= max(dy, -dy)*(cardW+gap) {
		if dx < 0 {
			l.Side = link.Left
		}
	} else {
		l.Side = link.Below
		if dy < 0 {
			l.Side = link.Above
		}
		v, size = dx, cardW
	}
	abs := max(v, -v)
	l.Offset = int32(min(14, (abs*20+size/2)/size) * 5)
	if abs <= 2 {
		l.Offset = 0
	}
	if v < 0 {
		l.Offset = -l.Offset
	}
	return l
}
func unpackMouse(b uintptr) (int, int) {
	return (int(int16(b))*96 + dpi/2) / dpi, (int(int16(b>>16))*96 + dpi/2) / dpi
}
func canEdit() bool { return stage == idle || stage == online && !remote }
func drag(msg, b uintptr) bool {
	x, y := unpackMouse(b)
	switch msg {
	case 0x201:
		if !canEdit() || page != devicesPage || legacySession {
			return false
		}
		a, c := center(options.Layout)
		if x < a-cardW/2 || x > a+cardW/2 || y < c-cardH/2 || y > c+cardH/2 {
			return false
		}
		original = options.Layout
		grabX, grabY = x-a, y-c
		dragging = true
		ui("SetCapture", mainWindow)
	case 0x200, 0x202:
		if !dragging {
			return false
		}
		if msg == 0x200 || x-grabX != cx || y-grabY != cy {
			options.Layout = snap(x-grabX, y-grabY)
		}
		if msg == 0x202 {
			dragging = false
			ui("ReleaseCapture")
			commit()
		}
	case 0x215, 0x1f:
		if !dragging {
			return false
		}
		dragging = false
		options.Layout = original
		ui("ReleaseCapture")
	default:
		return false
	}
	ui("InvalidateRect", mainWindow, 0, 0)
	return true
}
