package main

import (
	"linkdesk/link"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/ebitengine/purego/objc"
)

var transfers *link.Files
var fileLabel, fileButton id
var fileView link.FileStatus
var paired, showingRemote bool
var receiving atomic.Bool
var controlEpoch atomic.Uint64

func localConsent() bool { return paired && !receiving.Load() && !showingRemote }

func desktopFolder() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Desktop")
}

func downloadFolder() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Downloads", "LinkDesk")
}
func initDrops() {
	fileLabel = label(14, 139, 466, 30, 14, true, "")
	msg(fileLabel, "setTextColor:", msg(cls("NSColor"), "controlAccentColor"))
	fileButton = button(352, 138, 130, "查看请求", "fileAction:")
	bindFiles(nil)
	msg(window, "registerForDraggedTypes:", msg(cls("NSArray"), "arrayWithObject:", str("public.file-url")))
}
func bindFiles(f *link.Files) {
	if f == nil {
		paired = false
	}
	if transfers == f && f == nil && fileLabel == 0 {
		return
	}
	transfers = f
	fileView = link.FileStatus{}
	msg(addresses, "setHidden:", f != nil)
	msg(fileLabel, "setHidden:", f == nil)
	msg(fileButton, "setHidden:", true)
	if f != nil {
		displayFiles(f.Status())
	}
}
func displayFiles(v link.FileStatus) {
	fileView = v
	action := v.Action()
	w := float64(466)
	if action != "" {
		w = 330
		msg(fileButton, "setTitle:", str(action))
	}
	msg(fileButton, "setHidden:", action == "")
	msg(fileButton, "setEnabled:", !receiving.Load() || v.Phase != link.FileIncoming)
	msg(fileLabel, "setFrame:", rect{14, 139, w, 30})
	t := v.Text
	if t == "" {
		t = "把文件拖到此窗口发送给 Windows  ·  支持多选"
	}
	text(fileLabel, t)
	msg(fileLabel, "setToolTip:", str(t))
}
func pollFiles() {
	if transfers == nil {
		return
	}
	for len(transfers.Drags) > 0 {
		event := <-transfers.Drags
		if event.Kind == link.DragBegin {
			text(fileLabel, "松开鼠标申请复制到 Mac 桌面，按 Esc 取消")
		} else {
			displayFiles(transfers.Status())
		}
	}
	v := transfers.Status()
	if v == fileView {
		return
	}
	if v.Phase == link.FileIncoming && v.ID != fileView.ID {
		msg(app, "requestUserAttention:", int64(10))
	}
	displayFiles(v)
}
func dragOperation(_ id, _ objc.SEL, info id) uint64 {
	if transfers == nil || transfers.Status().Active() || msg(info, "draggingSourceOperationMask")&1 == 0 {
		return 0
	}
	return 1 // NSDragOperationCopy
}
func filePath(s id) string {
	if s == 0 {
		return ""
	}
	n := uint64(msg(s, "lengthOfBytesUsingEncoding:", uint64(4)))
	if n == 0 || n > 32768 {
		return ""
	}
	buf := make([]byte, n+1)
	if msg(s, "getCString:maxLength:encoding:", &buf[0], n+1, uint64(4))&1 == 0 {
		return ""
	}
	return string(buf[:n])
}
func performDrop(o id, sel objc.SEL, info id) bool {
	if dragOperation(o, sel, info) == 0 {
		return false
	}
	items := msg(msg(info, "draggingPasteboard"), "pasteboardItems")
	n := uint64(msg(items, "count"))
	if n == 0 || n > link.MaxFiles {
		text(fileLabel, "一次可拖入 1–16 个普通文件")
		return false
	}
	paths := make([]string, 0, n)
	for i := uint64(0); i < n; i++ {
		item := msg(items, "objectAtIndex:", i)
		raw := msg(item, "stringForType:", str("public.file-url"))
		if raw == 0 {
			return false
		}
		u := msg(cls("NSURL"), "URLWithString:", raw)
		if u == 0 || msg(u, "isFileURL")&1 == 0 {
			return false
		}
		host := filePath(msg(u, "host"))
		if host != "" && !strings.EqualFold(host, "localhost") {
			return false
		}
		p := filePath(msg(u, "path"))
		if !filepath.IsAbs(p) {
			return false
		}
		paths = append(paths, p)
	}
	return transfers.Drop(paths)
}
func fileAction() {
	f, v := transfers, fileView
	if f == nil {
		return
	}
	switch {
	case v.Phase == link.FileIncoming:
		if !localConsent() {
			return
		}
		epoch := controlEpoch.Load()
		a := msg(cls("NSAlert"), "new")
		defer msg(a, "release")
		msg(a, "setMessageText:", str("邻键 · 文件互传"))
		msg(a, "setInformativeText:", str(v.Question("Windows")))
		msg(a, "addButtonWithTitle:", str("拒绝"))
		msg(a, "addButtonWithTitle:", str("接收"))
		ok := msg(a, "runModal") == 1001
		if f != transfers || !localConsent() || epoch != controlEpoch.Load() {
			return
		}
		if ok {
			f.Accept(v.ID)
		} else {
			f.Cancel(v.ID)
		}
	case v.Active():
		f.Cancel(v.ID)
	case v.Folder != "":
		if st, e := os.Lstat(v.Folder); e == nil && st.IsDir() {
			u := msg(cls("NSURL"), "fileURLWithPath:isDirectory:", str(v.Folder), true)
			if msg(msg(cls("NSWorkspace"), "sharedWorkspace"), "openURL:", u)&1 != 0 {
				return
			}
		}
		text(fileLabel, "请查看「下载」里的 LinkDesk 文件夹")
	}
}
