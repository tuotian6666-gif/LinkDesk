package main

import (
	"fmt"
	"linkdesk/link"
	"unsafe"
)

type bitmap struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Rest          [6]uint32
}
type paintStruct struct {
	DC              uintptr
	Erase           int32
	Area            rect
	Restore, Update int32
	Padding         [32]byte
}
type drawItem struct {
	Type, ID, Item, Action, State uint32
	Handle, DC                    uintptr
	Area                          rect
	Data                          uintptr
}

const (
	ink   = 0x0F1F2E
	muted = 0x5B7180
	mint  = 0x008A73
	sea   = 0x047462
	pale  = 0xE6F7F2
	cloud = 0xF2F6F8
	line  = 0xDCE6EB
	white = 0xFFFFFF
)

var dpi = 96
var fonts = map[int]uintptr{}

func px(n int) int      { return (n*dpi + 48) / 96 }
func xy(n int) uintptr  { return uintptr(px(n)) }
func rgb(c int) uintptr { return uintptr(c>>16 | (c & 0xff00) | (c&255)<<16) }
func area(x, y, w, h int) rect {
	return rect{int32(px(x)), int32(px(y)), int32(px(x + w)), int32(px(y + h))}
}
func font(size int) uintptr {
	if f := fonts[size]; f != 0 {
		return f
	}
	weight := uintptr(400)
	if size < 0 {
		weight = 650
	}
	h := max(size, -size)
	face := "Microsoft YaHei UI"
	if h >= 32 {
		face = "Consolas"
	}
	f := draw("CreateFontW", uintptr(-px(h)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(str(face))))
	fonts[size] = f
	return f
}
func label(dc uintptr, s string, r rect, sz, c int, align uintptr) {
	draw("SetBkMode", dc, 1)
	draw("SetTextColor", dc, rgb(c))
	old := draw("SelectObject", dc, font(sz))
	ui("DrawTextW", dc, uintptr(unsafe.Pointer(str(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), align|0x824)
	draw("SelectObject", dc, old)
}
func box(dc uintptr, r rect, radius, fill, border int) {
	brush := draw("CreateSolidBrush", rgb(fill))
	pen := draw("CreatePen", 0, 1, rgb(border))
	b := draw("SelectObject", dc, brush)
	p := draw("SelectObject", dc, pen)
	draw("RoundRect", dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), xy(radius*2), xy(radius*2))
	draw("SelectObject", dc, b)
	draw("SelectObject", dc, p)
	draw("DeleteObject", brush)
	draw("DeleteObject", pen)
}
func fillWhite(dc uintptr, r rect) {
	ui("FillRect", dc, uintptr(unsafe.Pointer(&r)), draw("GetStockObject", 0))
}
func render(dc uintptr) {
	fillWhite(dc, area(0, 0, width, height))
	label(dc, "邻键", area(28, 11, 64, 46), -25, ink, 0)
	label(dc, "LinkDesk 2.3.1", area(88, 15, 108, 41), -14, muted, 0)
	status := []string{"未连接", "正在查找", "正在连接", "核对数字", "等待确认", "已连接", "断开中"}[stage]
	bg, fg := cloud, muted
	if stage == online {
		bg, fg = pale, mint
		status = "控制 Windows"
		if remote {
			status = "控制 Mac"
		}
	}
	box(dc, area(475, 20, 137, 28), 14, bg, bg)
	label(dc, "●  "+status, area(475, 20, 137, 28), -13, fg, 1)
	box(dc, area(28, 61, 584, 1), 0, line, line)
	msg := deviceHint()
	if page == mappingPage {
		renderEditor(dc)
		msg = editorHint
	} else {
		renderDevices(dc)
	}
	if notice := switchHint(); notice != "" && canEdit() && !recording {
		msg = notice
	}
	if saveWarning != "" {
		msg = saveWarning
	}
	if updates.Installing() {
		msg = "正在下载并校验更新，完成后将自动重启。"
	}
	label(dc, msg, area(12, 614, 616, 28), 13, muted, 1)
}
func renderDevices(dc uintptr) {
	title := "连接 Mac"
	if stage == online {
		title = "文件互传"
		renderFiles(dc)
	}
	label(dc, title, area(28, 68, 168, 32), -16, ink, 0)
	status := scanMessage
	if scanning {
		status = "正在查找…"
	}
	if stage != idle {
		status = "TLS 1.3  加密连接"
		if stage == online {
			route := "局域网"
			if tailSession {
				route = "Tailscale"
			}
			status = route + "   ·   TLS 1.3"
			if rttMS > 0 {
				status += fmt.Sprintf("   ·   往返 %d ms", rttMS)
			}
		}
	}
	label(dc, status, area(196, 68, 284, 32), 13, muted, 0)
	label(dc, "Mac IP", area(28, 147, 65, 40), -14, ink, 0)
	box(dc, area(98, 149, 233, 36), 7, white, line)
	label(dc, "局域网 / 100.x", area(341, 148, 122, 38), 13, muted, 0)
	heading := "屏幕布局"
	x := "拖动 MacBook，亮线表示可穿越的边缘"
	if options.Offset != 0 {
		x = fmt.Sprintf("沿边偏移 %+d%%    ·    共享边缘 %d%%", options.Offset, 100-max(options.Offset, -options.Offset))
	}
	if !options.Edge {
		x = "已关闭贴边切换"
		if options.Hot.Enabled {
			x += "，按 " + options.Hot.name() + " 切换控制"
		}
	}
	if stage == online {
		x = "Ctrl+Alt+Shift+F12   ·   紧急断开并返回 Windows"
	}
	if stage == checking || stage == waiting {
		heading = "配对确认"
		x = "请核对本次配对数字"
	}
	label(dc, heading, area(28, 195, 111, 33), -16, ink, 0)
	label(dc, x, area(146, 195, 466, 33), 13, muted, 2)
	box(dc, area(28, 232, 584, 246), 15, 0x1A3648, 0x264B61)
	if stage == checking || stage == waiting {
		label(dc, "两台电脑上的数字必须完全相同", area(44, 266, 552, 34), 16, 0xD6ECEF, 1)
		label(dc, code, area(44, 310, 552, 82), -52, 0x7CF7DD, 1)
		label(dc, "由你发起的请求才可以确认", area(44, 404, 552, 30), 14, 0xD6ECEF, 1)
	} else {
		drawScreens(dc)
	}

}
func drawScreens(dc uintptr) {
	for x := 56; x < 610; x += 24 {
		for y := 248; y < 468; y += 24 {
			draw("SetPixelV", dc, xy(x), xy(y), rgb(0x4E7284))
		}
	}
	macX, macY := center(options.Layout)
	for _, mac := range []bool{false, true} {
		x, y := cx-cardW/2, cy-cardH/2
		if mac {
			x, y = macX-cardW/2, macY-cardH/2
		}
		name, desc := "Windows", "本机"
		fill, stroke, text := 0x2D4F65, 0x9CC0CE, 0xE7F3F7
		if mac {
			name = "MacBook"
			desc = "拖动调整"
			if !canEdit() || legacySession {
				desc = "接收端"
			}
		}
		if remote == mac {
			fill, stroke, text = 0x16635B, 0x68F0D6, 0x9AF8E4
			if stage == online {
				desc = "正在控制"
			}
		}
		if mac && dragging {
			fill, stroke = 0x1E6C76, 0xFFFFFF
		}
		box(dc, area(x, y, cardW, cardH), 8, fill, stroke)
		box(dc, area(x+9, y+10, cardW-18, 1), 0, stroke, stroke)
		label(dc, name, area(x, y+11, cardW, 29), -17, white, 1)
		label(dc, desc, area(x, y+39, cardW, 22), 12, text, 1)
	}
	if !options.Edge {
		return
	}
	if options.Vertical() {
		x := max(cx, macX) - cardW/2
		y := (cy + macY) / 2
		box(dc, area(x, y-1, cardW-max(cx-macX, macX-cx), 3), 1, 0x7CF7DD, 0x7CF7DD)
	} else {
		y := max(cy, macY) - cardH/2
		x := (cx + macX) / 2
		box(dc, area(x-1, y, 3, cardH-max(cy-macY, macY-cy)), 1, 0x7CF7DD, 0x7CF7DD)
	}
}
func renderEditor(dc uintptr) {
	label(dc, "基础键位", area(28, 67, 126, 33), -16, ink, 0)
	sub := "Win 对应 Control，Alt 对应 Option"
	if !options.Swap {
		sub = "Ctrl 对应 Control，Alt 对应 Option"
	}
	label(dc, sub, area(169, 67, 443, 33), 13, muted, 2)
	label(dc, "Windows 按键", area(28, 159, 276, 34), -16, ink, 0)
	label(dc, "发送到 Mac", area(336, 159, 276, 34), -16, ink, 0)
	label(dc, "→", area(304, 202, 32, 32), -18, sea, 1)
	box(dc, area(28, 289, 584, 42), 7, pale, pale)
	preview := draft.String()
	if !draft.Valid() {
		preview = "请检查两侧按键，修饰键不能重复或单独组成来源组合键"
	}
	label(dc, preview, area(32, 289, 576, 42), -14, sea, 1)
	state := "新增规则"
	if editing >= 0 {
		state = fmt.Sprintf("正在编辑第 %d 条", editing+1)
	}
	label(dc, state, area(240, 341, 181, 36), 13, muted, 1)
	label(dc, fmt.Sprintf("自定义规则  ·  %d", len(options.Rules)), area(28, 384, 250, 33), -15, ink, 0)
	label(dc, "点击规则可编辑或删除", area(278, 384, 334, 33), 13, muted, 2)
	label(dc, "示例", area(28, 534, 64, 32), 14, muted, 0)
}
func paint(w uintptr) {
	var ps paintStruct
	dc := ui("BeginPaint", w, uintptr(unsafe.Pointer(&ps)))
	defer ui("EndPaint", w, uintptr(unsafe.Pointer(&ps)))
	if w == overlay {
		r := area(0, 0, overlayWidth(), 42)
		box(dc, r, 0, 0x163242, 0x264B61)
		label(dc, overlayHint(), r, -15, 0x8CF8E2, 1)
		return
	}
	buf := draw("CreateCompatibleDC", dc)
	img := draw("CreateCompatibleBitmap", dc, xy(width), xy(height))
	prev := draw("SelectObject", buf, img)
	render(buf)
	draw("BitBlt", dc, 0, 0, xy(width), xy(height), buf, 0, 0, 0x00CC0020)
	draw("SelectObject", buf, prev)
	draw("DeleteObject", img)
	draw("DeleteDC", buf)
}
func paintButton(b *drawItem) {
	dc, r := b.DC, b.Area
	fillWhite(dc, r)
	bg, fg, outline := cloud, ink, cloud
	size := -14
	txt := caption(int(b.ID))
	selected := false
	switch b.ID {
	case idFileAction:
		if fileView.Phase == link.FileIncoming {
			bg, fg, outline = mint, white, mint
		}
		if fileView.Active() && fileView.Phase != link.FileIncoming {
			fg = 0x9C3D28
		}
	case idHotRecord:
		selected = hotRecording
		size = -13
	case idUpdate:
		selected = updates.Available()
		size = -13
		fg = sea
	case idDevices, idMapping:
		selected = b.ID == idDevices && page == devicesPage || b.ID == idMapping && page == mappingPage
	case idRecord:
		selected = recording
		size = -13
	case idLeft, idRight, idAbove, idBelow:
		selected = options.Side == []int32{link.Left, link.Right, link.Above, link.Below}[b.ID-idLeft]
	case idSwap, idNative:
		selected = (b.ID == idSwap) == options.Swap
	case idSrcCtrl, idSrcAlt, idSrcShift, idSrcWin:
		selected = draft.Mods&(1<<(b.ID-idSrcCtrl)) != 0
		size = -13
	case idDstCtrl, idDstAlt, idDstShift, idDstCmd:
		selected = draft.With&(1<<(b.ID-idDstCtrl)) != 0
		size = -13
	case idSave, idDone:
		bg, fg, outline = mint, white, mint
	case idReset, idDelete:
		fg = 0x974A40
	case idMain:
		bg, fg, outline = mint, white, mint
		size = -16
		if stage == online || stage == waiting || stage == dialing {
			bg, fg, outline = 0xFFF1ED, 0x9C3D28, 0xF5D9D0
		}
	case idFind:
		fg = sea
	case idEdge, idAuto, idReverse, idQuick, idClipboard, idShake, idHot:
		if b.ID == idHot {
			selected = options.Hot.Enabled
		}
		selected = selected || b.ID == idEdge && options.Edge || b.ID == idAuto && options.Auto || b.ID == idReverse && options.Reverse || b.ID == idQuick && options.Quick || b.ID == idShake && options.Shake
		if b.ID == idClipboard {
			selected, _ = sharedBoard.State()
			if sharedBoard == nil {
				fg = muted
			}
		}
		v := int32(px(17))
		y := (r.Bottom - v) / 2
		bb := rect{1, y, v + 1, y + v}
		if selected {
			box(dc, bb, 4, mint, mint)
			pen := draw("CreatePen", 0, xy(2), rgb(white))
			old := draw("SelectObject", dc, pen)
			draw("MoveToEx", dc, xy(4), uintptr(y)+xy(8), 0)
			draw("LineTo", dc, xy(8), uintptr(y)+xy(12))
			draw("LineTo", dc, xy(14), uintptr(y)+xy(5))
			draw("SelectObject", dc, old)
			draw("DeleteObject", pen)
		} else {
			box(dc, bb, 4, white, 0x96AFB9)
		}
		r.Left = int32(px(25))
		label(dc, txt, r, 14, fg, 0)
		if b.State&16 != 0 {
			ui("DrawFocusRect", dc, uintptr(unsafe.Pointer(&r)))
		}
		return
	}
	if selected {
		bg, fg, outline = pale, sea, 0x74C7B6
	}
	if b.State&4 != 0 {
		fg = 0x81959F
	}
	if b.State&1 != 0 {
		bg = 0x11534F
		outline = bg
		fg = white
	}
	box(dc, r, 8, bg, outline)
	label(dc, txt, r, size, fg, 1)
	if b.State&16 != 0 {
		r.Left += 4
		r.Right -= 4
		r.Top += 4
		r.Bottom -= 4
		ui("DrawFocusRect", dc, uintptr(unsafe.Pointer(&r)))
	}
}
