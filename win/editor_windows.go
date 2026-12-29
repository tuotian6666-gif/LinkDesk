package main

import (
	"linkdesk/link"
	"unsafe"
)

var (
	recording  bool
	recordKeys map[int32]uint8
	draft      = link.Rule{From: link.MouseSource + 3, To: 33, With: link.Command}
	editing    = -1
	editorHint = "选择两侧的按键和修饰键，再保存。切换快捷键优先于普通映射。"
)

func stopRecording(msg string) {
	cancelRecording()
	editorHint = msg
	update()
}

// Read only messages addressed to the explicitly focused one-shot button.
// No global hook is used to create a shortcut.
func captureShortcut(msg message) bool {
	if !recording || msg.Window != buttons[idRecord] || page != mappingPage {
		return false
	}
	if msg.ID != 0x100 && msg.ID != 0x101 && msg.ID != 0x104 && msg.ID != 0x105 {
		return false
	}
	down := msg.ID == 0x100 || msg.ID == 0x104
	if msg.WParam == 0x1b {
		stopRecording("录入已取消。Esc 可在下拉菜单中选择。")
		return true
	}
	sc := int32(msg.LParam >> 16 & 0x1ff)
	if mod := link.SourceModifier(sc); mod != 0 {
		if down {
			recordKeys[sc] = mod
			return true
		}
		if _, held := recordKeys[sc]; !held {
			return true
		}
		delete(recordKeys, sc)
		if len(recordKeys) > 0 {
			return true
		}
	} else if !down {
		return true
	}
	var mods uint8
	for _, mod := range recordKeys {
		mods |= mod
	}
	if link.Reserved(sc, mods) {
		stopRecording("该组合已保留给紧急断开或系统截屏，不能映射。")
		return true
	}
	if options.Hot.matches(sc, mods) {
		stopRecording("该键已用于切换，请先修改或关闭下方「切换快捷键」。")
		return true
	}
	for _, choice := range link.SourceKeys {
		if choice.ID == sc {
			draft.From, draft.Mods = sc, mods
			setDraft(draft, editing)
			stopRecording("已录入来源键。选择右侧目标键，检查预览并保存。")
			return true
		}
	}
	stopRecording("未识别这个按键，请使用下拉列表。")
	return true
}

func insertString(w, op uintptr, s string) {
	send(w, op, 0, uintptr(unsafe.Pointer(str(s))))
}
func comboChoice(w uintptr, choices []link.Choice, k int32) {
	for i, c := range choices {
		if c.ID == k {
			send(w, 0x14e, uintptr(i), 0)
			return
		}
	}
}
func setDraft(r link.Rule, idx int) {
	draft = r
	editing = idx
	comboChoice(sourceBox, link.SourceKeys, draft.From)
	comboChoice(targetBox, link.TargetKeys, draft.To)
	send(ruleList, 0x186, uintptr(idx), 0)
}
func redrawList() {
	send(ruleList, 0x184, 0, 0)
	for _, r := range options.Rules {
		insertString(ruleList, 0x180, "   "+r.String())
	}
	if len(options.Rules) == 0 {
		insertString(ruleList, 0x180, "   暂无自定义规则。可用上方示例开始。")
	}
}
func initEditor() {
	for _, c := range link.SourceKeys {
		insertString(sourceBox, 0x143, c.Name)
	}
	for _, c := range link.TargetKeys {
		insertString(targetBox, 0x143, c.Name)
	}
	redrawList()
	setDraft(draft, -1)
}
func editorSelection(id int) {
	switch id {
	case idSource:
		i := int(int32(send(sourceBox, 0x147, 0, 0)))
		if i >= 0 && i < len(link.SourceKeys) {
			draft.From = link.SourceKeys[i].ID
		}
	case idTarget:
		i := int(int32(send(targetBox, 0x147, 0, 0)))
		if i >= 0 && i < len(link.TargetKeys) {
			draft.To = link.TargetKeys[i].ID
		}
		if draft.To == link.Disabled {
			draft.With = 0
		}
	case idList:
		i := int(int32(send(ruleList, 0x188, 0, 0)))
		if i >= 0 && i < len(options.Rules) {
			setDraft(options.Rules[i], i)
			editorHint = "编辑选中的规则，或点击「新建」添加另一条。"
		}
	}
	update()
}
func editorClick(id int) {
	switch {
	case id == idRecord:
		if recording {
			stopRecording("录入已取消。")
			return
		}
		ui("SetFocus", buttons[idRecord])
		recording = true
		learning.Store(true)
		recordKeys = make(map[int32]uint8)
		editorHint = "请按下来源单键或快捷键。Esc 取消，系统快捷键和鼠标键可用列表选择。"
	case id >= idSrcCtrl && id < idSrcCtrl+4:
		draft.Mods ^= 1 << (id - idSrcCtrl)
	case id >= idDstCtrl && id < idDstCtrl+4:
		if draft.To == link.Disabled {
			editorHint = "禁用按键时无需选择目标修饰键。"
			update()
			return
		}
		draft.With ^= 1 << (id - idDstCtrl)
	case id == idSwap || id == idNative:
		options.Swap = id == idSwap
		editorHint = "基础键位已保存。自定义规则优先，切换到 Mac 后生效。"
		commit()
		return
	case id == idNew:
		setDraft(link.Rule{From: 0x3b, To: 0x31, With: link.Command}, -1)
		editorHint = "可更改示例，点「保存规则」后生效。"
	case id == idBack || id == idForward || id == idSwitch:
		r := link.Rule{From: 515, With: link.Command, To: 33}
		if id == idForward {
			r.From = 516
			r.To = 30
		}
		if id == idSwitch {
			r.From = 0x0f
			r.Mods = link.Option
			r.To = 48
		}
		idx := -1
		for i, v := range options.Rules {
			if r.SameSource(v) {
				idx = i
				break
			}
		}
		setDraft(r, idx)
		editorHint = "已填入示例，请检查两侧键位后点击保存。"
	case id == idSave:
		if link.Reserved(draft.From, draft.Mods) {
			editorHint = "该组合已保留给紧急断开或系统截屏，不能映射。"
			update()
			return
		}
		if options.Hot.matches(draft.From, draft.Mods) {
			editorHint = "该键已用于切换，请先修改或关闭下方「切换快捷键」。"
			update()
			return
		}
		if !draft.Valid() {
			editorHint = "请检查修饰键。单独映射 Ctrl、Alt、Win、Shift 时，请取消左侧附加键。"
			update()
			return
		}
		for i, r := range options.Rules {
			if i != editing && draft.SameSource(r) {
				editorHint = "此来源按键已有规则，请选中下方原规则再修改。"
				update()
				return
			}
		}
		if editing < 0 {
			if len(options.Rules) >= 256 {
				editorHint = "已达到 256 条规则上限。"
				update()
				return
			}
			options.Rules = append(options.Rules, draft)
			editing = len(options.Rules) - 1
		} else {
			options.Rules[editing] = draft
		}
		redrawList()
		setDraft(draft, editing)
		editorHint = "规则已保存。下次切换到 Mac 时应用。"
		commit()
		return
	case id == idDelete:
		if editing < 0 || editing >= len(options.Rules) {
			return
		}
		options.Rules = append(options.Rules[:editing], options.Rules[editing+1:]...)
		redrawList()
		setDraft(draft, -1)
		editorHint = "已删除。重新保存可恢复刚才的规则。"
		commit()
		return
	case id == idReset:
		if ui("MessageBoxW", mainWindow, uintptr(unsafe.Pointer(str("清除全部自定义规则并恢复 Ctrl 对应 Command？屏幕布局将保留。"))), uintptr(unsafe.Pointer(str("恢复默认键位"))), 0x124) != 6 {
			return
		}
		options.Swap = true
		options.Rules = nil
		redrawList()
		setDraft(link.Rule{From: 515, With: link.Command, To: 33}, -1)
		editorHint = "已恢复默认键位。"
		commit()
		return
	}
	update()
}
