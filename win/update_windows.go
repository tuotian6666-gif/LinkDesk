package main

import (
	"linkdesk/updater"
	"unsafe"
)

var updating bool
var updates updater.Controller

func updateMessage(text string, style uintptr) uintptr {
	return ui("MessageBoxW", mainWindow, uintptr(unsafe.Pointer(str(text))), uintptr(unsafe.Pointer(str("邻键 · 软件更新"))), style)
}
func init() {
	updates = updater.Controller{
		Dispatch: queue,
		Active: func() bool {
			return stage == idle && !dragging && !learning.Load() && ui("GetForegroundWindow") == mainWindow
		},
		Reserve: func() bool {
			if stage != idle || updating || dragging || learning.Load() {
				return false
			}
			updating = true
			return true
		},
		Release: func() { updating = false },
		Refresh: update,
		Confirm: func(text string) bool {
			return updateMessage(text+"\n\n现在安装并重启吗？", 0x124) == 6
		},
		Notice: func(text string) { updateMessage(text, 0x40) },
		Quit:   func() { ui("PostMessageW", mainWindow, 0x10, 0, 0) },
	}
}
