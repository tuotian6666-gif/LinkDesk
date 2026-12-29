package main

import (
	"fmt"
	"linkdesk/link"

	"github.com/ebitengine/purego/objc"
)

// The model and every AppKit object below belong to the main thread.
var settingsButton, panel, panelView, syncNote, sideBox, offsetBox, hotBox, resetHot id
var checks [7]id
var modifiers [4]id
var keyChoices []link.Choice
var directions = [...]int32{link.Left, link.Right, link.Above, link.Below}
var preferences *link.PreferenceSync
var snapshot link.PreferenceUpdate
var awaiting bool

func panelLabel(x, y, w float64, title string, bold bool) id {
	l := labelIn(panelView, x, y, w, 22, 13, bold, title)
	msg(l, "setAlignment:", int64(0))
	if !bold {
		msg(l, "setTextColor:", msg(cls("NSColor"), "secondaryLabelColor"))
	}
	return l
}
func check(x, y, w float64, title string) id {
	b := msg(cls("NSButton"), "checkboxWithTitle:target:action:", str(title), delegate, objc.RegisterName("editSettings:"))
	msg(b, "setFrame:", rect{x, y, w, 24})
	msg(panelView, "addSubview:", b)
	return b
}
func popup(x, y, w float64, titles []string) id {
	b := msg(msg(cls("NSPopUpButton"), "alloc"), "initWithFrame:pullsDown:", rect{x, y, w, 30}, false)
	for _, title := range titles {
		msg(b, "addItemWithTitle:", str(title))
	}
	msg(b, "setTarget:", delegate)
	msg(b, "setAction:", objc.RegisterName("editSettings:"))
	msg(panelView, "addSubview:", b)
	msg(b, "release")
	return b
}
func initPreferences() {
	settingsButton = button(16, 350, 116, "配对设置…", "settings:")
	msg(settingsButton, "setHidden:", true)
	panel = msg(msg(cls("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:", rect{0, 0, 506, 455}, uint64(3), uint64(2), false)
	msg(panel, "setTitle:", str("邻键  ·  配对设置"))
	msg(panel, "setReleasedWhenClosed:", false)
	msg(panel, "center")
	panelView = msg(panel, "contentView")
	panelLabel(24, 412, 458, "Mac 相对 Windows 的位置", true)
	sideBox = popup(20, 371, 147, []string{"←  左侧", "→  右侧", "↑  上方", "↓  下方"})
	offsetBox = popup(173, 371, 155, nil)
	panelLabel(24, 336, 458, "切换与操作", true)
	titles := []string{"贴边切换", "快速切换", "反向滚动", "Ctrl 映射为 Command", "摇动放大 Windows 指针", "Windows 自动发现"}
	for i, t := range titles {
		checks[i] = check(24+float64(i%2)*237, 304-float64(i/2)*33, 224, t)
	}
	panelLabel(24, 194, 458, "Windows 切换快捷键", true)
	checks[6] = check(24, 158, 115, "启用快捷键")
	var names []string
	for _, k := range link.SourceKeys {
		if link.SourceModifier(k.ID) == 0 {
			keyChoices = append(keyChoices, k)
			names = append(names, k.Name)
		}
	}
	for i := int32(13); i <= 24; i++ {
		sc := i - 13 + 0x64
		if i == 24 {
			sc = 0x76
		}
		name := fmt.Sprintf("F%d", i)
		keyChoices = append(keyChoices, link.Choice{ID: sc, Name: name})
		names = append(names, name)
	}
	hotBox = popup(147, 154, 191, names)
	resetHot = buttonIn(panelView, 346, 152, 136, "恢复 F12", "editSettings:")
	for i, n := range []string{"Ctrl", "Alt", "Shift", "Win"} {
		modifiers[i] = check(24+float64(i)*116, 121, 100, n)
	}
	panelLabel(24, 87, 458, "紧急断开固定为 Ctrl+Alt+Shift+F12，始终在 Windows 上使用。", false)
	panelLabel(24, 62, 458, "剪贴板和文件接收由本机确认。自定义按键映射请在 Windows 编辑。", false)
	syncNote = panelLabel(24, 21, 458, "正在读取 Windows 设置…", true)
	msg(syncNote, "setTextColor:", msg(cls("NSColor"), "controlAccentColor"))
}
func bindPreferences(s *link.PreferenceSync) {
	preferences = s
	snapshot = link.PreferenceUpdate{}
	awaiting = false
	msg(settingsButton, "setHidden:", s == nil)
	msg(settingsButton, "setEnabled:", false)
	if s == nil {
		msg(panel, "orderOut:", id(0))
	}
}
func showSettings() {
	if preferences != nil && snapshot.Revision > 0 {
		msg(panel, "makeKeyAndOrderFront:", id(0))
	}
}
func setEnabled(enabled bool) {
	for _, b := range checks {
		msg(b, "setEnabled:", enabled)
	}
	for _, b := range []id{sideBox, offsetBox, resetHot} {
		msg(b, "setEnabled:", enabled)
	}
	for _, b := range modifiers {
		msg(b, "setEnabled:", enabled && snapshot.Hot.Enabled)
	}
	msg(hotBox, "setEnabled:", enabled && snapshot.Hot.Enabled)
}
func reflectSettings() {
	p := snapshot
	for i, d := range directions {
		if p.Side == d {
			msg(sideBox, "selectItemAtIndex:", int64(i))
		}
	}
	msg(offsetBox, "removeAllItems")
	negative, positive := "向上", "向下"
	if p.Vertical() {
		negative, positive = "向左", "向右"
	}
	for n := int32(-70); n <= 70; n += 5 {
		title := "居中对齐"
		if n < 0 {
			title = fmt.Sprintf("%s %d%%", negative, -n)
		}
		if n > 0 {
			title = fmt.Sprintf("%s %d%%", positive, n)
		}
		msg(offsetBox, "addItemWithTitle:", str(title))
	}
	idx := (p.Offset + 70) / 5
	if p.Offset%5 != 0 {
		idx = 29
		msg(offsetBox, "addItemWithTitle:", str(fmt.Sprintf("偏移 %+d%%", p.Offset)))
	}
	msg(offsetBox, "selectItemAtIndex:", int64(idx))
	for i, v := range [...]bool{p.Edge, p.Quick, p.Reverse, p.Swap, p.Shake, p.Auto, p.Hot.Enabled} {
		state := int64(0)
		if v {
			state = 1
		}
		msg(checks[i], "setState:", state)
	}
	for i, b := range modifiers {
		msg(b, "setState:", int64(p.Hot.Mods>>i&1))
	}
	for i, k := range keyChoices {
		if k.ID == p.Hot.Scan {
			msg(hotBox, "selectItemAtIndex:", int64(i))
			break
		}
	}
	setEnabled(!awaiting)
}
func pollPreferences() {
	for {
		u, ok := preferences.Poll()
		if !ok {
			return
		}
		if u.Revision <= snapshot.Revision {
			continue
		}
		snapshot = u
		awaiting = false
		msg(settingsButton, "setEnabled:", true)
		reflectSettings()
		note := "已与 Windows 同步，修改后自动保存"
		if receiving.Load() {
			note = "已同步，当前返回方式保留至下次切换"
		}
		if u.Result == link.SessionOnly {
			note = "Windows 保存失败，修改仅在本次运行生效"
		}
		if u.Result == link.Conflict {
			note = "Windows 正在编辑或设置已更新，请检查后重试"
		}
		text(syncNote, note)
	}
}
func editSettings(sender id) {
	if preferences == nil || awaiting || snapshot.Revision == 0 {
		return
	}
	u := snapshot
	u.Result = link.Saved
	side, offset, hot := int(msg(sideBox, "indexOfSelectedItem")), int(msg(offsetBox, "indexOfSelectedItem")), int(msg(hotBox, "indexOfSelectedItem"))
	if side < 0 || side >= len(directions) || offset < 0 || offset > 29 || hot < 0 || hot >= len(keyChoices) {
		return
	}
	u.Side = directions[side]
	if offset < 29 {
		u.Offset = int32(offset*5 - 70)
	}
	if sender == sideBox {
		u.Offset = 0
	}
	for i, b := range []*bool{&u.Edge, &u.Quick, &u.Reverse, &u.Swap, &u.Shake, &u.Auto, &u.Hot.Enabled} {
		*b = msg(checks[i], "state") == 1
	}
	u.Hot.Scan = keyChoices[hot].ID
	u.Hot.Mods = 0
	for i, b := range modifiers {
		if msg(b, "state") == 1 {
			u.Hot.Mods |= 1 << i
		}
	}
	if sender == resetHot {
		u.Hot = link.Shortcut{Enabled: true, Scan: 0x58}
	}
	if !u.Valid() {
		reflectSettings()
		text(syncNote, "此组合已保留给紧急断开或系统截屏，请换一个。")
		return
	}
	if !preferences.Send(u) {
		reflectSettings()
		text(syncNote, "未能发送设置，请检查连接后重试。")
		return
	}
	awaiting = true
	setEnabled(false)
	text(syncNote, "正在同步到 Windows…")
}
