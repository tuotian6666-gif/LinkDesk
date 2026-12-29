package main

import (
	"linkdesk/link"
	"runtime"
	"syscall"
	"unsafe"
)

const width, height = 640, 710
const (
	idDevices = 100 + iota
	idMapping
	idAuto
	idFind
	idLeft
	idRight
	idAbove
	idBelow
	idCenter
	idEdge
	idReverse
	idQuick
	idClipboard
	idShake
	idUpdate
	idHot
	idHotRecord
	idHotReset
	idFileAction
	idMain
	idCancel
	idSwap
	idNative
	idReset
	idSrcCtrl
	idSrcAlt
	idSrcShift
	idSrcWin
	idDstCtrl
	idDstAlt
	idDstShift
	idDstCmd
	idNew
	idSave
	idDelete
	idBack
	idForward
	idSwitch
	idRecord
	idDone
	idDeviceBox
	idSource
	idTarget
	idList
)
const devicesPage = 0
const mappingPage = 1

var page int
var deviceBox, sourceBox, targetBox, ruleList uintptr
var (
	mainWindow, edit, overlay, instance uintptr
	buttons                             = map[int]uintptr{}
	wndProc                             = syscall.NewCallback(windowProc)
)

type windowClass struct {
	Size, Style                              uint32
	Proc                                     uintptr
	ExtraClass, ExtraWindow                  int32
	Instance, Icon, Cursor, Background, Menu uintptr
	ClassName                                *uint16
	SmallIcon                                uintptr
}

func flag(x bool) uintptr {
	if x {
		return 1
	}
	return 0
}
func caption(id int) string {
	switch id {
	case idFileAction:
		return fileView.Action()
	case idHot:
		return "切换快捷键"
	case idHotRecord:
		if hotRecording {
			return "请按下新快捷键…"
		}
		return options.Hot.name() + "    ·    重新录入"
	case idHotReset:
		return "恢复 F12"
	case idShake:
		return "摇动放大鼠标"
	case idUpdate:
		return updates.Caption()
	case idFind:
		if scanning {
			return "查找中"
		}
		return "刷新"
	case idClipboard:
		on, ready := sharedBoard.State()
		if ready {
			return "剪贴板同步中"
		}
		if on {
			return "等待 Mac 开启"
		}
		return "同步剪贴板"
	case idRecord:
		if recording {
			return "等待按键"
		}
		return "按键录入"
	case idMain:
		return []string{"连接 MacBook", "正在查找…", "取消连接", "数字一致，确认连接", "取消配对", "断开连接", "正在断开…"}[stage]
	case idSave:
		if editing >= 0 {
			return "保存修改"
		}
		return "保存规则"
	}
	return map[int]string{idDevices: "设备与屏幕", idMapping: "按键映射", idLeft: "←  左侧", idRight: "右侧  →", idAbove: "↑  上方", idBelow: "↓  下方", idCenter: "居中对齐", idAuto: "自动发现", idEdge: "贴边切换", idReverse: "反向滚动", idQuick: "快速切换", idCancel: "取消", idSwap: "Ctrl → Command", idNative: "Win → Command", idReset: "恢复默认键位", idSrcCtrl: "Ctrl", idSrcAlt: "Alt", idSrcShift: "Shift", idSrcWin: "Win", idDstCtrl: "Control", idDstAlt: "Option", idDstShift: "Shift", idDstCmd: "Cmd", idNew: "新建", idDelete: "删除", idBack: "侧键 1 后退", idForward: "侧键 2 前进", idSwitch: "Alt + Tab 切换应用", idDone: "返回设备与屏幕"}[id]
}
func button(id, x, y, w, h int) {
	style := uintptr(0x5001000B)
	if id == idRecord || id == idHotRecord {
		style |= 0x4000
	}
	buttons[id] = ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(str("BUTTON"))), uintptr(unsafe.Pointer(str(caption(id)))), style, xy(x), xy(y), xy(w), xy(h), mainWindow, uintptr(id), instance, 0)
}
func address() string {
	var b [64]uint16
	ui("GetWindowTextW", edit, uintptr(unsafe.Pointer(&b[0])), 64)
	return syscall.UTF16ToString(b[:])
}
func nativeControl(kind string, id int, style uintptr, x, y, w, h int) uintptr {
	child := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(str(kind))), 0, 0x50010000|style, xy(x), xy(y), xy(w), xy(h), mainWindow, uintptr(id), instance, 0)
	send(child, 0x30, font(15), 1)
	if kind == "COMBOBOX" {
		send(child, 0x153, ^uintptr(0), xy(27))
		send(child, 0x153, 0, xy(24))
	}
	return child
}
func showControl(w uintptr, visible, enabled bool) {
	if w == 0 {
		return
	}
	ui("EnableWindow", w, flag(enabled && visible))
	show := uintptr(0)
	if visible {
		show = 5
	}
	ui("ShowWindow", w, show)
}
func visibleButton(id int) bool {
	if id == idFileAction {
		return page == devicesPage && stage == online && transfers != nil && fileView.Action() != ""
	}
	if id == idFind && stage == online {
		return false
	}
	if id == idDevices || id == idMapping || id == idUpdate || id >= idHot && id <= idHotReset {
		return true
	}
	if id == idCancel {
		return page == devicesPage && stage == checking
	}
	if page == mappingPage {
		return id >= idSwap
	}
	return id < idSwap
}
func update() {
	if mainWindow == 0 {
		return
	}
	if remote || !options.Shake {
		hideLocator()
	}
	if recording && (page != mappingPage || !canEdit()) || hotRecording && !canEdit() {
		cancelRecording()
		editorHint = "按键录入已取消。"
	}
	for id, w := range buttons {
		enabled := canEdit()
		switch id {
		case idHotRecord:
			enabled = enabled && options.Hot.Enabled
		case idUpdate:
			enabled = stage == idle && !updates.Busy()
		case idDevices, idDone:
			enabled = true
		case idClipboard:
			enabled = stage == online && !remote && sharedBoard != nil
		case idFind:
			enabled = stage == idle && !scanning
		case idMain:
			enabled = stage != stopping && !updating
		case idCancel:
			enabled = stage == checking
		case idAbove, idBelow:
			enabled = enabled && !legacySession
		case idDelete:
			enabled = enabled && editing >= 0
		}
		showControl(w, visibleButton(id), enabled)
		ui("SetWindowTextW", w, uintptr(unsafe.Pointer(str(caption(id)))))
	}
	showControl(deviceBox, page == devicesPage && stage != online, stage == idle)
	showControl(edit, page == devicesPage, true)
	send(edit, 0xcf, flag(stage != idle), 0)
	for _, w := range []uintptr{sourceBox, targetBox, ruleList} {
		showControl(w, page == mappingPage, canEdit())
	}
	x := 28
	if stage == checking {
		x = 158
	}
	ui("MoveWindow", buttons[idMain], xy(x), xy(650), xy(612-x), xy(44), 1)
	ui("RedrawWindow", mainWindow, 0, 0, 0x81)
}
func click(id int) {
	if recording && id != idRecord || hotRecording && id != idHotRecord {
		cancelRecording()
		editorHint = "按键录入已取消。"
	}
	switch id {
	case idFileAction:
		if stage == online && !remote {
			fileAction()
		}
		return
	case idUpdate:
		if stage == idle && !updating {
			updates.Check(scanContext, true)
		}
		return
	case idFind:
		hint = initialHint
		find()
		return
	case idMain:
		action()
		return
	case idCancel:
		end()
		return
	case idDevices, idDone:
		page = devicesPage
		update()
		return
	}
	if !canEdit() {
		return
	}
	switch id {
	case idHot:
		options.Hot.Enabled = !options.Hot.Enabled
	case idHotReset:
		options.Hot = defaultSwitch()
	case idHotRecord:
		if hotRecording {
			cancelRecording()
		} else if options.Hot.Enabled {
			ui("SetFocus", buttons[idHotRecord])
			hotRecording = true
			recordKeys = make(map[int32]uint8)
			learning.Store(true)
		}
		update()
		return
	case idMapping:
		page = mappingPage
		update()
		return
	case idLeft, idRight, idAbove, idBelow:
		index := id - idLeft
		if legacySession && index >= 2 {
			return
		}
		options.Layout = link.Layout{Side: []int32{link.Left, link.Right, link.Above, link.Below}[index]}
	case idCenter:
		options.Offset = 0
	case idEdge:
		options.Edge = !options.Edge
	case idClipboard:
		if stage == online && sharedBoard != nil {
			sharedBoard.Toggle()
			pollBoard()
			update()
		}
		return
	case idQuick:
		options.Quick = !options.Quick
	case idShake:
		options.Shake = !options.Shake
		configureLocator()
	case idReverse:
		options.Reverse = !options.Reverse
	case idAuto:
		options.Auto = !options.Auto
		if options.Auto {
			find()
		}
	default:
		if id >= idSwap && id <= idDone {
			editorClick(id)
		}
		return
	}
	commit()
}
func windowProc(w, msg, a, b uintptr) uintptr {
	if w == mainWindow && drag(msg, b) {
		return 0
	}
	switch msg {
	case 0x233:
		if w == mainWindow {
			dropFiles(a)
			return 0
		}
	case 0x113:
		if w == mainWindow && a == 50 {
			pollPreferences()
			return 0
		}
		if w == mainWindow && a == 49 {
			tickEdge()
			return 0
		}
		if w == mainWindow && a == 48 {
			pollFiles()
			return 0
		}
		if w == mainWindow && a == 46 {
			updates.Tick(scanContext)
			return 0
		}
		if w == mainWindow && a == 47 {
			tickLocator()
			return 0
		}
		if w == mainWindow && a == 45 {
			pollBoard()
			return 0
		}
		if w == mainWindow && a == 44 && options.Auto && stage == idle && !dragging {
			find()
		}
		return 0
	case 0x20:
		if w == overlay {
			ui("SetCursor", 0)
			return 1
		}
	case 0x0f:
		paint(w)
		return 0
	case 0x14:
		return 1
	case 0x133, 0x138:
		draw("SetTextColor", a, rgb(ink))
		draw("SetBkColor", a, rgb(white))
		return draw("GetStockObject", 0)
	case 0x2b:
		if b != 0 {
			// The generic LPARAM is only a DRAWITEMSTRUCT for WM_DRAWITEM.
			var item drawItem
			call(kernel, "RtlMoveMemory", uintptr(unsafe.Pointer(&item)), b, unsafe.Sizeof(item))
			paintButton(&item)
			return 1
		}
	case 0x111:
		id, n := int(a&65535), a>>16
		switch {
		case id == idHotRecord && n == 7 && hotRecording:
			cancelRecording()
			update()
		case id == idRecord && n == 7 && recording:
			stopRecording("按键录入已取消。")
		case id == 99 && n == 0x300:
			addressChanged()
		case id == idDeviceBox && n == 1:
			deviceChanged()
			hint = initialHint
			update()
		case (id == idSource || id == idTarget || id == idList) && n == 1:
			editorSelection(id)
		case n == 0 && b != 0 && buttons[id] == b:
			click(id)
		}
		return 0
	case 0x8001:
		for len(pending) > 0 {
			(<-pending)()
		}
		return 0
	case 0x2b1:
		if a == 7 || a == 2 || a == 4 {
			end()
		}
	case 0x218:
		if a == 4 {
			end()
		}
	case 0x7e:
		end()
	case 0x1c:
		if a == 0 && (recording || hotRecording) {
			stopRecording("窗口失去焦点，录入已取消。")
		}
	case 0x10:
		if w == mainWindow {
			if updates.Installing() {
				return 0
			}
			hideLocator()
			ui("KillTimer", w, 46)
			ui("KillTimer", w, 47)
			stopDiscovery()
			ui("KillTimer", w, 44)
			stopBoard()
			bindPreferences(nil)
			if cancel != nil {
				cancel()
			}
			closeFiles()
			ui("DestroyWindow", mainWindow)
			return 0
		}
	case 2:
		if w == mainWindow {
			call(wts, "WTSUnRegisterSessionNotification", mainWindow)
			ui("PostQuitMessage", 0)
			return 0
		}
	}
	return ui("DefWindowProcW", w, msg, a, b)
}
func create() bool {
	instance = call(kernel, "GetModuleHandleW", 0)
	ui("SetProcessDPIAware")
	dc := ui("GetDC", 0)
	dpi = int(draw("GetDeviceCaps", dc, 88))
	ui("ReleaseDC", 0, dc)
	var work rect
	ui("SystemParametersInfoW", 48, 0, uintptr(unsafe.Pointer(&work)), 0)
	if work.Bottom > work.Top {
		dpi = max(72, min(dpi, int(work.Bottom-work.Top)*96/(height+54)))
	}
	class := "LinkDeskWindow2"
	var wc windowClass
	wc.Size = uint32(unsafe.Sizeof(wc))
	wc.Proc = wndProc
	wc.Instance = instance
	wc.ClassName = str(class)
	wc.Cursor = ui("LoadCursorW", 0, 32512)
	for i := uintptr(1); i < 24 && wc.Icon == 0; i++ {
		wc.Icon = ui("LoadIconW", instance, i)
	}
	if ui("RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return false
	}
	style := uintptr(0x02CA0000) // caption, system menu, minimize, clip children
	r := area(0, 0, width, height)
	ui("AdjustWindowRectEx", uintptr(unsafe.Pointer(&r)), style, 0, 0)
	w, h := r.Right-r.Left, r.Bottom-r.Top
	x, y := (work.Left+work.Right-w)/2, (work.Top+work.Bottom-h)/2
	mainWindow = ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(str(class))), uintptr(unsafe.Pointer(str("邻键  ·  LinkDesk 2.3.1"))), style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, instance, 0)
	if mainWindow == 0 {
		return false
	}
	overlay = ui("CreateWindowExW", 0x08000088, uintptr(unsafe.Pointer(str(class))), uintptr(unsafe.Pointer(str("LinkDesk"))), 0x80000000, 0, 0, xy(360), xy(42), 0, 0, instance, 0)
	button(idDevices, 190, 17, 100, 35)
	button(idMapping, 296, 17, 84, 35)
	button(idUpdate, 386, 17, 83, 35)
	button(idShake, 472, 150, 140, 34)
	button(idAuto, 507, 68, 105, 32)
	deviceBox = nativeControl("COMBOBOX", idDeviceBox, 0x200003, 28, 106, 476, 238)
	button(idFind, 514, 104, 98, 36)
	button(idFileAction, 504, 104, 108, 36)
	edit = nativeControl("EDIT", 99, 0x80, 110, 157, 209, 22)
	send(edit, 0xc5, 15, 0)
	send(edit, 0x1501, 1, uintptr(unsafe.Pointer(str("例如 192.168.1.25"))))
	for i, id := range []int{idLeft, idRight, idAbove, idBelow, idCenter} {
		button(id, 28+i*119, 489, 108, 35)
	}
	button(idEdge, 28, 531, 136, 34)
	button(idReverse, 169, 531, 122, 34)
	button(idQuick, 308, 531, 119, 34)
	button(idClipboard, 447, 531, 165, 34)
	button(idHot, 28, 575, 136, 34)
	button(idHotRecord, 169, 575, 316, 34)
	button(idHotReset, 496, 575, 116, 34)
	button(idCancel, 28, 650, 120, 44)
	button(idMain, 28, 650, 584, 44)
	button(idSwap, 28, 105, 187, 35)
	button(idNative, 225, 105, 187, 35)
	button(idReset, 464, 105, 148, 35)
	button(idRecord, 208, 160, 96, 30)
	sourceBox = nativeControl("COMBOBOX", idSource, 0x200003, 28, 202, 276, 276)
	targetBox = nativeControl("COMBOBOX", idTarget, 0x200003, 336, 202, 276, 276)
	for i := 0; i < 4; i++ {
		button(idSrcCtrl+i, 28+i*70, 247, 66, 32)
		button(idDstCtrl+i, 336+i*70, 247, 66, 32)
	}
	button(idNew, 28, 341, 100, 36)
	button(idDelete, 136, 341, 100, 36)
	button(idSave, 424, 341, 188, 36)
	ruleList = nativeControl("LISTBOX", idList, 0xa00101, 28, 423, 584, 102)
	button(idBack, 96, 534, 136, 32)
	button(idForward, 240, 534, 136, 32)
	button(idSwitch, 384, 534, 228, 32)
	button(idDone, 28, 650, 584, 44)
	initEditor()
	applyDevices(nil)
	update()
	return edit != 0 && overlay != 0 && buttons[idMain] != 0 && deviceBox != 0 && sourceBox != 0 && targetBox != 0 && ruleList != 0
}
func main() {
	runtime.LockOSThread()
	if int32(call(ole, "OleInitialize", 0)) >= 0 {
		defer call(ole, "OleUninitialize")
	}
	loadConfig()
	if !create() {
		ui("MessageBoxW", 0, uintptr(unsafe.Pointer(str("窗口初始化失败，请重新打开邻键。"))), uintptr(unsafe.Pointer(str("LinkDesk"))), 16)
		return
	}
	setupEdge()
	defer destroyEdge()
	call(wts, "WTSRegisterSessionNotification", mainWindow, 0)
	ui("ShowWindow", mainWindow, 5)
	ui("UpdateWindow", mainWindow)
	ui("SetFocus", buttons[idDevices])
	ui("SetTimer", mainWindow, 44, 6000, 0)
	configureLocator()
	ui("SetTimer", mainWindow, 46, 60000, 0)
	updates.Tick(scanContext)
	if options.Auto {
		find()
	}
	var msg message
	for int32(ui("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		if recordSwitch(msg) || captureShortcut(msg) {
			continue
		}
		if msg.ID == 0x100 && msg.WParam == 9 {
			next := ui("GetNextDlgTabItem", mainWindow, ui("GetFocus"), flag(ui("GetKeyState", 16)&0x8000 != 0))
			if next != 0 {
				ui("SetFocus", next)
			}
			continue
		}
		if msg.ID == 0x100 && (msg.WParam == 13 || msg.WParam == 27) && (msg.Window == deviceBox || msg.Window == sourceBox || msg.Window == targetBox) && send(msg.Window, 0x157, 0, 0) != 0 {
			ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
			continue
		}
		if msg.ID == 0x100 && msg.WParam == 13 {
			if msg.Window == edit && stage == idle {
				action()
			} else if msg.Window != edit && msg.Window != ruleList && msg.Window != deviceBox && msg.Window != sourceBox && msg.Window != targetBox {
				send(msg.Window, 0xf5, 0, 0)
			}
			continue
		}
		if msg.ID == 0x100 && msg.WParam == 27 && stage != idle {
			end()
			continue
		}
		ui("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		ui("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}
