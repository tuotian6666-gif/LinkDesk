package main

import (
	"linkdesk/link"
	"strings"
	"syscall"
	"unsafe"
)

const unicodeText = 13

var sharedBoard *link.Clipboard
var lastBoardReady bool
var privateFormats []uintptr

type windowsBoard struct{}

func (windowsBoard) Sequence() uint64 { return uint64(uint32(ui("GetClipboardSequenceNumber"))) }
func (windowsBoard) ReadText() (string, bool) {
	if ui("OpenClipboard", mainWindow) == 0 {
		return "", false
	}
	defer ui("CloseClipboard")
	if privateFormats == nil {
		for _, name := range []string{"ExcludeClipboardContentFromMonitorProcessing", "CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"} {
			id := ui("RegisterClipboardFormatW", uintptr(unsafe.Pointer(str(name))))
			if id != 0 {
				privateFormats = append(privateFormats, id)
			}
		}
	}
	for _, id := range privateFormats {
		if ui("IsClipboardFormatAvailable", id) != 0 {
			return "", true
		}
	}
	if ui("IsClipboardFormatAvailable", 15) != 0 || ui("IsClipboardFormatAvailable", unicodeText) == 0 {
		return "", true
	}
	h := ui("GetClipboardData", unicodeText)
	if h == 0 {
		return "", false
	}
	size := call(kernel, "GlobalSize", h)
	if size < 2 || size > 4*(link.MaxClipboard+2) || size%2 != 0 {
		return "", true
	}
	p := call(kernel, "GlobalLock", h)
	if p == 0 {
		return "", false
	}
	defer call(kernel, "GlobalUnlock", h)
	buf := make([]uint16, size/2)
	call(kernel, "RtlMoveMemory", uintptr(unsafe.Pointer(&buf[0])), p, size)
	return strings.ReplaceAll(syscall.UTF16ToString(buf), "\r\n", "\n"), true
}
func (windowsBoard) WriteText(s string) bool {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	raw, err := syscall.UTF16FromString(s)
	if err != nil {
		return false
	}
	size := uintptr(len(raw) * 2)
	h := call(kernel, "GlobalAlloc", 0x42, size)
	if h == 0 {
		return false
	}
	defer func() {
		if h != 0 {
			call(kernel, "GlobalFree", h)
		}
	}()
	p := call(kernel, "GlobalLock", h)
	if p == 0 {
		return false
	}
	call(kernel, "RtlMoveMemory", p, uintptr(unsafe.Pointer(&raw[0])), size)
	call(kernel, "GlobalUnlock", h)
	if ui("OpenClipboard", mainWindow) == 0 {
		return false
	}
	defer ui("CloseClipboard")
	if ui("EmptyClipboard") == 0 || ui("SetClipboardData", unicodeText, h) == 0 {
		return false
	}
	h = 0
	return true
}
func stopBoard() {
	ui("KillTimer", mainWindow, 45)
	sharedBoard = nil
	lastBoardReady = false
}
func pollBoard() {
	if stage != online || sharedBoard == nil {
		return
	}
	_, ready := sharedBoard.State()
	if ready != lastBoardReady {
		lastBoardReady = ready
		update()
	}
	if ready {
		sharedBoard.Poll(windowsBoard{})
	}
}
