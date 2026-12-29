package main

import "linkdesk/updater"

var updateButton id
var updates updater.Controller

func refreshUpdates() {
	msg(updateButton, "setTitle:", str(updates.Caption()))
	msg(updateButton, "setEnabled:", !busy.Load() && !updates.Busy())
}
func alertUpdate(s string, confirm bool) bool {
	alert := msg(cls("NSAlert"), "new")
	defer msg(alert, "release")
	msg(alert, "setMessageText:", str("邻键 · 软件更新"))
	msg(alert, "setInformativeText:", str(s))
	if confirm {
		msg(alert, "addButtonWithTitle:", str("稍后"))
		msg(alert, "addButtonWithTitle:", str("安装并重启"))
	} else {
		msg(alert, "addButtonWithTitle:", str("好"))
	}
	return msg(alert, "runModal") == 1001
}
func init() {
	updates = updater.Controller{
		Dispatch: func(f func()) {
			select {
			case changes <- f:
			case <-root.Done():
			}
		},
		Active:  func() bool { return !busy.Load() && closeConn == nil && msg(app, "isActive")&1 != 0 },
		Reserve: func() bool { return closeConn == nil && busy.CompareAndSwap(false, true) },
		Release: func() { busy.Store(false); refreshUpdates() },
		Refresh: refreshUpdates,
		Confirm: func(s string) bool {
			return alertUpdate(s+"\n更新后可能需要重新授予辅助功能权限。", true)
		},
		Notice: func(s string) { alertUpdate(s, false) },
		Quit:   func() { msg(app, "terminate:", id(0)) },
	}
}
