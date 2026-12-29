package main

import (
	"image"
	"image/png"
	"linkdesk/link"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Optional hidden-window smoke test. It never installs hooks or sends input.
func TestWindow(t *testing.T) {
	dir := os.Getenv("LINKDESK_PREVIEWS")
	if dir == "" {
		t.Skip("specify a directory in LINKDESK_PREVIEWS")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	configFile = filepath.Join(t.TempDir(), "settings-v2.json")
	options = defaults()
	publish()
	if !create() {
		t.Fatal("create failed")
	}
	defer ui("DestroyWindow", mainWindow)
	for i := idDevices; i <= idDone; i++ {
		if buttons[i] == 0 {
			t.Fatalf("button %d", i)
		}
	}
	if send(mainWindow, 0x7f, 1, 0) == 0 && ui("GetClassLongPtrW", mainWindow, ^uintptr(13)) == 0 {
		t.Fatal("no icon")
	}
	t.Logf("dpi %d, %d x %d", dpi, px(width), px(height))
	found := []link.Device{{IP: "192.168.1.25", Name: "MacBook-Air", Status: link.Available}, {IP: "192.168.1.28", Name: "MacBook-Pro", Status: link.NeedsAccess}}
	applyDevices(found)
	if address() != "192.168.1.25" || send(deviceBox, 0x146, 0, 0) != 3 {
		t.Fatal("automatic discovery did not fill the device box")
	}
	if !strings.Contains(comboText(deviceBox), "MacBook-Air") {
		t.Fatal("device box has no caption")
	}
	snapshot(t, dir, "window2")
	checkSwitchControls(t)
	if options.Shake || caption(idUpdate) != "检查更新" || caption(idShake) != "摇动放大鼠标" {
		t.Fatal("new control defaults")
	}
	send(buttons[idShake], 0xf5, 0, 0)
	if pref, e := readConfig(configFile); e != nil || !pref.Shake || !options.Shake {
		t.Fatal("shake setting was not saved")
	}
	ts := link.Device{IP: "100.66.20.7", Name: "MacBook-Air", Status: link.TailOnline}
	applyDevices(append(found, ts))
	send(deviceBox, 0x14e, 3, 0)
	send(mainWindow, 0x111, idDeviceBox|0x10000, deviceBox)
	if address() != ts.IP || !strings.Contains(comboText(deviceBox), "Tailscale") || !strings.Contains(deviceHint(), "Tailscale") {
		t.Fatal("tailnet picker")
	}
	snapshot(t, dir, "tailscale2")
	send(buttons[idHotReset], 0xf5, 0, 0)
	send(buttons[idShake], 0xf5, 0, 0)
	if pref, e := readConfig(configFile); e != nil || pref.Shake || options.Shake {
		t.Fatal("shake setting was not disabled")
	}
	send(buttons[idQuick], 0xf5, 0, 0)
	if options.Quick {
		t.Fatal("quick mode toggle")
	}
	send(buttons[idQuick], 0xf5, 0, 0)
	applyDevices(found)
	send(deviceBox, 0x14e, 2, 0)
	send(mainWindow, 0x111, idDeviceBox|0x10000, deviceBox)
	if selectedIP != "192.168.1.28" || address() != selectedIP {
		t.Fatal("device selection failed")
	}
	if !strings.Contains(deviceHint(), "辅助功能") {
		t.Fatal("missing permission hint")
	}
	applyDevices(nil)
	if address() != selectedIP {
		t.Fatal("first missed scan cleared selection")
	}
	applyDevices(found[:1])
	if address() != "" || selectedIP != found[1].IP {
		t.Fatal("silently switched to a different Mac")
	}
	applyDevices(found)
	if address() != found[1].IP {
		t.Fatal("did not restore the selected Mac")
	}
	ui("SetWindowTextW", edit, uintptr(unsafe.Pointer(str("192.168.1.25"))))
	applyDevices([]link.Device{{IP: "192.168.1.8", Name: "Other Mac", Status: link.Available}})
	if !manual {
		t.Fatal("manual override not retained")
	}
	if address() != "192.168.1.25" {
		t.Fatal("edit failed")
	}
	applyDevices(found)
	send(deviceBox, 0x14e, 1, 0)
	send(mainWindow, 0x111, idDeviceBox|0x10000, deviceBox)
	if manual || selectedIP != found[0].IP {
		t.Fatal("could not leave manual mode")
	}
	send(buttons[idLeft], 0xf5, 0, 0)
	if options.Side != link.Left {
		t.Fatal("left option failed")
	}
	mouse := func(msg uintptr, x, y int) { send(mainWindow, msg, 0, xy(x)|xy(y)<<16) }
	mouse(0x201, cx-cardW-gap, cy)
	mouse(0x200, cx+36, cy-cardH-gap)
	mouse(0x202, cx+36, cy-cardH-gap)
	if options.Side != link.Above || options.Offset != 25 {
		t.Fatalf("drag selection %#v", options)
	}
	snapshot(t, dir, "layout2")
	send(buttons[idMapping], 0xf5, 0, 0)
	if page != mappingPage {
		t.Fatal("tab failure")
	}
	send(buttons[idBack], 0xf5, 0, 0)
	send(buttons[idSave], 0xf5, 0, 0)
	send(buttons[idSwitch], 0xf5, 0, 0)
	send(buttons[idSave], 0xf5, 0, 0)
	if len(options.Rules) != 2 || send(ruleList, 0x18b, 0, 0) != 2 {
		t.Fatal("rule insert failed")
	}
	if comboText(sourceBox) != "Tab" || comboText(targetBox) != "Tab" {
		t.Fatal("unexpected recorded example", comboText(sourceBox), comboText(targetBox))
	}
	snapshot(t, dir, "editor2")
	send(buttons[idNew], 0xf5, 0, 0)
	send(buttons[idRecord], 0xf5, 0, 0)
	for _, key := range []uint32{0x1d, 0x2a, 0x20} {
		if !captureShortcut(message{Window: buttons[idRecord], ID: 0x100, LParam: uintptr(key) << 16}) {
			t.Fatal("record input")
		}
	}
	if recording || draft.From != 0x20 || draft.Mods != link.Control|link.Shift {
		t.Fatal("recorded invalid shortcut", draft)
	}
	checkRecording(t)
	send(ruleList, 0x186, 0, 0)
	send(mainWindow, 0x111, idList|0x10000, ruleList)
	comboChoice(targetBox, link.TargetKeys, 8)
	send(mainWindow, 0x111, idTarget|0x10000, targetBox)
	send(buttons[idSave], 0xf5, 0, 0)
	saved, e := readConfig(configFile)
	if e != nil || len(saved.Rules) != 2 || saved.Rules[0].To != 8 || saved.Offset != 25 {
		t.Fatal(saved, e)
	}
	send(buttons[idDelete], 0xf5, 0, 0)
	if len(options.Rules) != 1 {
		t.Fatal("rule delete failed")
	}
	send(buttons[idDone], 0xf5, 0, 0)
	applyDevices(append(found, ts))
	send(deviceBox, 0x14e, 3, 0)
	send(mainWindow, 0x111, idDeviceBox|0x10000, deviceBox)
	stage = checking
	code = "1234  5678"
	hint = "两边的 8 位数字完全一致时，才在两台电脑上确认。"
	update()
	if ui("IsWindowEnabled", buttons[idUpdate]) != 0 || updates.Reserve() {
		t.Fatal("update during pairing")
	}
	snapshot(t, dir, "pair2")
	stage = online
	sharedBoard = link.NewClipboard(t.Context(), false)
	bindFiles(link.NewFiles(t.Context(), false, t.TempDir()))
	defer bindFiles(nil)
	bindPreferences(link.NewPreferenceSync(t.Context(), link.Protocol, false))
	defer bindPreferences(nil)
	checkPairedPreferences(t)
	update()
	send(buttons[idClipboard], 0xf5, 0, 0)
	if caption(idClipboard) != "等待 Mac 开启" {
		t.Fatal("clipboard opt-in")
	}
	send(buttons[idClipboard], 0xf5, 0, 0)
	if caption(idClipboard) != "同步剪贴板" {
		t.Fatal("clipboard opt-out")
	}
	tailSession = true
	rttMS = 8
	remote = true
	hint = returnHint()
	update()
	if ui("IsWindowEnabled", buttons[idShake]) != 0 || ui("IsWindowEnabled", buttons[idUpdate]) != 0 || updates.Reserve() {
		t.Fatal("controls were enabled on Mac")
	}
	snapshot(t, dir, "connected2")
}
func checkPairedPreferences(t *testing.T) {
	t.Helper()
	initial := options.shared()
	u := link.PreferenceUpdate{Revision: revision, Preferences: initial}
	u.Side, u.Offset, u.Quick, u.Shake = link.Left, -35, false, true
	u.Hot = link.Shortcut{Enabled: true, Scan: 0x43, Mods: link.Control}
	u.Reverse, u.Auto, u.Swap = true, false, false
	remote = true
	activeHot = options.Hot
	applyPreferences(u)
	stored, err := readConfig(configFile)
	if err != nil || stored.shared() != u.Preferences || published.Load().shared() != u.Preferences || len(stored.Rules) != 1 || !strings.Contains(overlayHint(), "F12") {
		t.Fatal("paired settings, persistence or active return", err)
	}
	if on, _ := sharedBoard.State(); on || transfers.DesktopAllowed() {
		t.Fatal("remote consent")
	}
	remote = false
	u.Edge = false
	applyPreferences(u)
	if !options.Edge {
		t.Fatal("stale edit replaced new settings")
	}
	applyPreferences(link.PreferenceUpdate{Revision: revision, Preferences: initial})
	if options.shared() != initial {
		t.Fatal("snapshot not restored")
	}
}
func checkRecording(t *testing.T) {
	t.Helper()
	start := func() {
		send(buttons[idRecord], 0xf5, 0, 0)
		if !recording {
			t.Fatal("recording did not start")
		}
	}
	key := func(id uint32, sc, vk uintptr) {
		if !captureShortcut(message{Window: buttons[idRecord], ID: id, WParam: vk, LParam: sc << 16}) {
			t.Fatal("recording did not consume focused key")
		}
	}
	for _, vk := range []uintptr{0x1b, 0x7b} {
		before := draft
		start()
		if captureShortcut(message{Window: edit, ID: 0x100, LParam: 0x20 << 16}) {
			t.Fatal("captured input from a different control")
		}
		sc := uintptr(1)
		if vk == 0x7b {
			sc = 0x58
		}
		key(0x100, sc, vk)
		if recording || draft != before {
			t.Fatal("reserved shortcut changed the draft")
		}
	}
	start()
	key(0x100, 0x1d, 0x11)
	key(0x100, 0x2a, 0x10)
	key(0x101, 0x1d, 0x11)
	key(0x100, 0x20, 'D')
	if recording || draft.From != 0x20 || draft.Mods != link.Shift {
		t.Fatal("released modifier leaked into rule", draft)
	}
	start()
	key(0x104, 0x138, 0x12)
	key(0x105, 0x138, 0x12)
	if recording || draft.From != 0x138 || draft.Mods != 0 {
		t.Fatal("right Alt not recorded", draft)
	}
	start()
	send(mainWindow, 0x111, idRecord|7<<16, buttons[idRecord])
	if recording {
		t.Fatal("recording did not stop on lost focus")
	}
}
func comboText(w uintptr) string {
	var buf [256]uint16
	ui("GetWindowTextW", w, uintptr(unsafe.Pointer(&buf[0])), 256)
	return syscall.UTF16ToString(buf[:])
}
func snapshot(t *testing.T, dir, name string) {
	winDC := ui("GetDC", mainWindow)
	defer ui("ReleaseDC", mainWindow, winDC)
	dc := draw("CreateCompatibleDC", winDC)
	defer draw("DeleteDC", dc)
	bmi := bitmap{Size: 40, Width: int32(px(width)), Height: -int32(px(height)), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	buffer := draw("CreateDIBSection", winDC, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bits == nil {
		t.Fatal("DIB creation failed")
	}
	defer draw("DeleteObject", buffer)
	prev := draw("SelectObject", dc, buffer)
	defer draw("SelectObject", dc, prev)
	render(dc)
	for i, b := range buttons {
		if !visibleButton(i) {
			continue
		}
		var r rect
		ui("GetWindowRect", b, uintptr(unsafe.Pointer(&r)))
		ui("MapWindowPoints", 0, mainWindow, uintptr(unsafe.Pointer(&r)), 2)
		saved := draw("SaveDC", dc)
		draw("SetViewportOrgEx", dc, uintptr(r.Left), uintptr(r.Top), 0)
		item := drawItem{DC: dc, ID: uint32(i), Handle: b, Area: rect{0, 0, r.Right - r.Left, r.Bottom - r.Top}}
		if send(mainWindow, 0x2b, uintptr(i), uintptr(unsafe.Pointer(&item))) != 1 {
			t.Fatal("WM_DRAWITEM failed")
		}
		draw("RestoreDC", dc, saved)
	}
	controls := []uintptr{edit}
	if stage != online {
		controls = append(controls, deviceBox)
	}
	if page == mappingPage {
		controls = []uintptr{sourceBox, targetBox, ruleList}
	}
	for _, w := range controls {
		var r rect
		ui("GetWindowRect", w, uintptr(unsafe.Pointer(&r)))
		ui("MapWindowPoints", 0, mainWindow, uintptr(unsafe.Pointer(&r)), 2)
		saved := draw("SaveDC", dc)
		draw("IntersectClipRect", dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
		draw("SetViewportOrgEx", dc, uintptr(r.Left), uintptr(r.Top), 0)
		if w == ruleList || w == edit {
			send(w, 0x317, dc, 0x1e)
		} else {
			send(w, 0x318, dc, 4)
			// WM_PRINTCLIENT paints the frame of a hidden dropdown but can
			// omit the selection. Render its actual native caption for PNGs.
			text := comboText(w)
			if text == "" {
				t.Fatalf("%s: no selection in combo %d", name, w)
			}
			field := rect{int32(px(5)), int32(px(4)), r.Right - r.Left - int32(px(24)), r.Bottom - r.Top - int32(px(4))}
			c := ink
			if ui("IsWindowEnabled", w) == 0 {
				c = muted
			}
			// Clear the field to avoid overprinting on themes that paint it.
			fillWhite(dc, field)
			label(dc, text, field, 15, c, 0)
		}
		draw("RestoreDC", dc, saved)
	}
	draw("GdiFlush")
	im := image.NewRGBA(image.Rect(0, 0, px(width), px(height)))
	raw := unsafe.Slice((*byte)(bits), len(im.Pix))
	for i := 0; i < len(raw); i += 4 {
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = raw[i+2], raw[i+1], raw[i], 255
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
}
func TestSyntheticInput(t *testing.T) {
	q := make(chan link.Frame, 8)
	current = &capture{remote: true, output: q, settings: settings{Swap: true}}
	defer func() { current = nil }()
	ctrl := keyData{Virtual: 0xa2, Scan: 0x1d}
	keyHook(0, 0x100, &ctrl)
	k := keyData{Virtual: 67, Scan: 0x2e}
	keyHook(0, 0x100, &k)
	k.Flags = 0x80
	keyHook(0, 0x101, &k)
	ctrl.Flags = 0x80
	keyHook(0, 0x101, &ctrl)
	m := mouseData{Data: 0xff880000}
	mouseHook(0, 0x20a, &m)
	mouseHook(0, 0x201, &m)
	mouseHook(0, 0x202, &m)
	for _, f := range []link.Frame{{Kind: link.Key, X: 55, Y: 1}, {Kind: link.Key, X: 8, Y: 1}, {Kind: link.Key, X: 8}, {Kind: link.Key, X: 55}, {Kind: link.Scroll, Y: -120}, {Kind: link.Button, Y: 1}, {Kind: link.Button}} {
		select {
		case got := <-q:
			if got != f {
				t.Fatalf("%v != %v", got, f)
			}
		default:
			t.Fatal("missing event")
		}
	}
}
