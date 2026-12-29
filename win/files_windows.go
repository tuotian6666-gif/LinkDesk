package main

import (
	"linkdesk/link"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var shellFiles = syscall.NewLazyDLL("shell32.dll")
var transfers *link.Files
var fileView link.FileStatus

func downloadFolder() string {
	folder := syscall.GUID{Data1: 0x374de290, Data2: 0x123f, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xc4, 0x92, 0x5e, 0x46, 0x7b}}
	p := knownFolder(folder, "Downloads")
	if p == "" {
		return ""
	}
	return filepath.Join(p, "LinkDesk")
}
func desktopFolder() string {
	return knownFolder(syscall.GUID{Data1: 0xb4bfcc3a, Data2: 0xdb2c, Data3: 0x424c, Data4: [8]byte{0xb0, 0x29, 0x7f, 0xe9, 0x9a, 0x87, 0xc6, 0x41}}, "Desktop")
}
func knownFolder(folder syscall.GUID, fallback string) string {
	var p *uint16
	result := call(shellFiles, "SHGetKnownFolderPath", uintptr(unsafe.Pointer(&folder)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if p != nil {
		defer call(syscall.NewLazyDLL("ole32.dll"), "CoTaskMemFree", uintptr(unsafe.Pointer(p)))
		if result == 0 {
			n := call(kernel, "lstrlenW", uintptr(unsafe.Pointer(p)))
			if n > 0 && n < 32768 {
				return syscall.UTF16ToString(unsafe.Slice(p, n))
			}
		}
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return ""
	}
	return filepath.Join(home, fallback)
}
func bindFiles(f *link.Files) {
	transfers = f
	fileView = f.Status()
	call(shellFiles, "DragAcceptFiles", mainWindow, flag(f != nil))
	ui("KillTimer", mainWindow, 48)
	ui("KillTimer", mainWindow, 49)
	edgeReceiving.Store(false)
	if edgeBadge != 0 {
		ui("ShowWindow", edgeBadge, 0)
	}
	resetEdge()
	if f != nil {
		ui("SetTimer", mainWindow, 48, 125, 0)
		ui("SetTimer", mainWindow, 49, 16, 0)
	}
}
func closeFiles() {
	f := transfers
	bindFiles(nil)
	if f != nil {
		select {
		case <-f.Closed():
		case <-time.After(1500 * time.Millisecond):
		}
	}
}
func fileDialog(body string, flags uintptr) uintptr {
	return ui("MessageBoxW", mainWindow, uintptr(unsafe.Pointer(str(body))), uintptr(unsafe.Pointer(str("邻键 · 文件互传"))), flags)
}
func dropPaths(handle uintptr) []string {
	n := call(shellFiles, "DragQueryFileW", handle, 0xffffffff, 0, 0)
	if n == 0 || n > link.MaxFiles {
		return nil
	}
	paths := make([]string, 0, n)
	for i := uintptr(0); i < n; i++ {
		size := call(shellFiles, "DragQueryFileW", handle, i, 0, 0)
		if size == 0 || size >= 32768 {
			return nil
		}
		buf := make([]uint16, size+1)
		if call(shellFiles, "DragQueryFileW", handle, i, uintptr(unsafe.Pointer(&buf[0])), size+1) != size {
			return nil
		}
		paths = append(paths, syscall.UTF16ToString(buf))
	}
	return paths
}
func dropFiles(handle uintptr) {
	defer call(shellFiles, "DragFinish", handle)
	if transfers == nil || stage != online || remote {
		return
	}
	if !transfers.Drop(dropPaths(handle)) {
		fileDialog("请在当前传输结束后拖入 1–16 个普通文件。", 0x40)
		return
	}
	page = devicesPage
	update()
}
func pollFiles() {
	if transfers == nil || stage != online {
		return
	}
	v := transfers.Status()
	if v == fileView {
		return
	}
	old := fileView
	fileView = v
	if v.Phase == link.FileIncoming && v.ID != old.ID {
		if !learning.Load() {
			page = devicesPage
		}
		ui("FlashWindow", mainWindow, 1)
		if v.Desktop && !remote {
			update()
			fileAction()
			return
		}
	}
	if old.Phase != v.Phase || old.Action() != v.Action() {
		update()
		return
	}
	if page == devicesPage {
		r := area(28, 102, 584, 42)
		ui("InvalidateRect", mainWindow, uintptr(unsafe.Pointer(&r)), 0)
	}
}
func fileAction() {
	f, v := transfers, fileView
	if f == nil {
		return
	}
	switch {
	case v.Phase == link.FileIncoming:
		result := fileDialog(v.Question("Mac"), 0x124)
		if transfers != f || stage != online {
			return
		}
		if result == 6 {
			f.Accept(v.ID)
		} else {
			f.Cancel(v.ID)
		}
	case v.Active():
		f.Cancel(v.ID)
	case v.Folder != "":
		if s, e := os.Lstat(v.Folder); e == nil && s.IsDir() {
			if call(shellFiles, "ShellExecuteW", mainWindow, uintptr(unsafe.Pointer(str("open"))), uintptr(unsafe.Pointer(str(v.Folder))), 0, 0, 1) > 32 {
				return
			}
		}
		fileDialog("无法打开目录，请查看「下载」里的 LinkDesk 文件夹。", 0x40)
	}
}
func renderFiles(dc uintptr) {
	w := 584
	if fileView.Action() != "" {
		w = 466
	}
	t := fileView.Text
	if t == "" {
		t = "将文件拖到此窗口发送给 Mac    ·    支持多选"
	}
	fg, bg, border := sea, pale, 0x99D9C7
	if transfers == nil {
		t = "对方版本不支持文件互传，请将两端升级至 2.3"
		fg, bg, border = muted, cloud, line
	}
	if fileView.Phase == link.FileFailed {
		fg, bg, border = 0x9C3D28, 0xfff1ed, 0xf5d9d0
	}
	box(dc, area(28, 104, w, 36), 8, bg, border)
	label(dc, t, area(40, 105, w-24, 32), -13, fg, 1)
	if p := fileView.Percent(); p > 0 && fileView.Active() {
		box(dc, area(34, 136, int(p)*(w-12)/100, 3), 1, mint, mint)
	}
}
