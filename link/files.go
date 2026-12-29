package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	fileOffer byte = 15 + iota
	fileAccept
	fileBlock
	fileAck
	fileSeal
	fileSaved
	fileStop
	DragBegin
	DragEnd
	DragReturn
	edgeOffer
)
const windowBlocks = 8
const handoffWindow = 180 * time.Millisecond
const replyWait = 2 * time.Minute
const stallWait = 45 * time.Second

var errPacket = errors.New("invalid file message")

type FilePhase int

const (
	FileIdle FilePhase = iota
	FileWaiting
	FileIncoming
	FileSending
	FileReceiving
	FileComplete
	FileFailed
)

type FileStatus struct {
	ID                    int32
	Phase                 FilePhase
	Text, Details, Folder string
	Bytes, Total          int64
	Desktop               bool
}

func (s FileStatus) Active() bool { return s.Phase >= FileWaiting && s.Phase <= FileReceiving }
func (s FileStatus) Action() string {
	switch {
	case s.Phase == FileIncoming:
		return "查看请求"
	case s.Active():
		return "取消传输"
	case s.Folder != "":
		return "打开文件夹"
	}
	return ""
}
func (s FileStatus) Question(from string) string {
	if s.Desktop {
		return fmt.Sprintf("允许 %s 在本次连接中拖放文件到桌面吗？\n\n本批共 %s\n%s\n同名文件自动编号。允许后，后续跨屏拖放会直接保存，断开连接后重置。", from, FileSize(s.Total), s.Details)
	}
	return fmt.Sprintf("接收来自 %s 的文件吗？合计 %s\n\n%s\n将保存到「下载 / LinkDesk」下的独立文件夹。\n只接收自己认识的文件，接收后不会自动打开。", from, FileSize(s.Total), s.Details)
}
func (s FileStatus) Percent() int64 {
	if s.Phase == FileComplete {
		return 100
	}
	if s.Total == 0 {
		return 0
	}
	return min(99, s.Bytes*100/s.Total)
}

type fileEvent struct {
	kind  byte
	id    int32
	data  []byte
	paths []string
}
type Files struct {
	ctx           context.Context
	inbox         string
	events        chan fileEvent
	control       chan fileEvent
	view          atomic.Pointer[FileStatus]
	closed        chan struct{}
	next          int32
	Desktop       string
	Drags         chan Frame
	Layout        atomic.Pointer[Layout]
	allowed       atomic.Bool
	priorityUntil atomic.Int64
}

// Leave room in the shared TLS stream during an edge approach or handoff.
func (f *Files) prioritizeInput() {
	if f != nil {
		f.priorityUntil.Store(time.Now().Add(handoffWindow).UnixMilli())
	}
}
func (f *Files) limits() (int, int) {
	if time.Now().UnixMilli() < f.priorityUntil.Load() {
		return 2, 4096
	}
	return windowBlocks, fileBlockSize
}

// Call only after Pair succeeds and ALPN selects protocol 4 or later. A single
// worker owns file handles. The session reader never waits for a UI prompt.
func NewFiles(ctx context.Context, mac bool, inbox string) *Files {
	id := int32(1)
	if mac {
		id = 2
	}
	return &Files{ctx: ctx, inbox: inbox, events: make(chan fileEvent, windowBlocks*2+4), control: make(chan fileEvent, 4), closed: make(chan struct{}), next: id, Drags: make(chan Frame, 8)}
}
func (f *Files) Status() FileStatus {
	if f != nil {
		if p := f.view.Load(); p != nil {
			return *p
		}
	}
	return FileStatus{}
}
func (f *Files) Closed() <-chan struct{} { return f.closed }
func (f *Files) command(e fileEvent) bool {
	if f == nil || f.ctx.Err() != nil {
		return false
	}
	select {
	case f.control <- e:
		return true
	default:
		return false
	}
}
func (f *Files) Drop(paths []string) bool {
	if len(paths) == 0 || len(paths) > MaxFiles || f.Status().Active() {
		return false
	}
	return f.command(fileEvent{kind: fileOffer, paths: slices.Clone(paths)})
}
func (f *Files) DropDesktop(paths []string) bool {
	if len(paths) == 0 || len(paths) > MaxFiles || f.Status().Active() {
		return false
	}
	return f.command(fileEvent{kind: edgeOffer, paths: slices.Clone(paths)})
}
func (f *Files) RequestReturn(token, ratio int32) bool {
	if token <= 0 || ratio < 0 || ratio > 10000 || f.Status().Active() {
		return false
	}
	return f.command(fileEvent{kind: DragReturn, id: token, data: (Frame{Kind: DragReturn, X: token, Y: ratio}).packet()})
}
func (m Frame) packet() []byte { p := m.Bytes(); return p[:] }
func (f *Files) AllowDesktop(allow bool) {
	if f != nil {
		f.allowed.Store(allow)
	}
}
func (f *Files) DesktopAllowed() bool { return f != nil && f.allowed.Load() }
func (f *Files) Signal(m Frame) error {
	if f == nil {
		return errPacket
	}
	switch m.Kind {
	case DragReturn:
		if m.X <= 0 || m.Y < 0 || m.Y > 10000 {
			return errPacket
		}
	case DragBegin:
		if m.X <= 0 || m.X > MaxFiles || m.Y != 0 {
			return errPacket
		}
	case DragEnd:
		if m.X < 0 || m.Y < 0 || m.Y > 1 {
			return errPacket
		}
	default:
		return errPacket
	}
	select {
	case f.Drags <- m:
		return nil
	default:
		return errPacket
	}
}
func (f *Files) Accept(id int32) bool { return f.command(fileEvent{kind: fileAccept, id: id}) }
func (f *Files) Cancel(id int32) bool { return f.command(fileEvent{kind: fileStop, id: id}) }
func (f *Files) handle(h Frame, r io.Reader) error {
	if f == nil || h.X <= 0 {
		return errPacket
	}
	switch h.Kind {
	case fileOffer, edgeOffer, fileBlock:
		if h.Y <= 0 || h.Y > fileBlockSize {
			return errPacket
		}
	case fileSeal:
		if h.Y != sha256.Size {
			return errPacket
		}
	case fileAccept, fileAck, fileStop, fileSaved:
		if h.Y != 0 {
			return errPacket
		}
	default:
		return errPacket
	}
	e := fileEvent{kind: h.Kind, id: h.X, data: make([]byte, h.Y)}
	if _, err := io.ReadFull(r, e.data); err != nil {
		return err
	}
	select {
	case f.events <- e:
		return nil
	case <-f.ctx.Done():
		return f.ctx.Err()
	default:
		return errPacket
	}
}

type batch struct {
	FileStatus
	files       []FileInfo
	up          upload
	down        *download
	digest      hash.Hash
	expiry      time.Time
	outstanding int
	sealed      bool
}

func (b *batch) close() { b.up.close(); b.down.discard() }
func (b *batch) begin(id int32, list []FileInfo, phase FilePhase) {
	total, _ := validateBatch(list)
	var details strings.Builder
	for _, v := range list {
		fmt.Fprintf(&details, "%s   ·   %s\n", v.Name, FileSize(v.Size))
	}
	*b = batch{files: list, digest: sha256.New(), expiry: time.Now().Add(replyWait),
		FileStatus: FileStatus{ID: id, Phase: phase, Total: total, Details: details.String()}}
}
func (b *batch) title() string {
	if len(b.files) == 1 {
		return b.files[0].Name
	}
	return fmt.Sprintf("%d 个文件", len(b.files))
}

func (f *Files) Run(conn net.Conn, stop context.CancelFunc) {
	defer close(f.closed)
	var b batch
	var lastOffer int32
	defer b.close()
	var last time.Time
	publish := func(force bool) {
		if !force && time.Since(last) < 100*time.Millisecond {
			return
		}
		v := b.FileStatus
		switch v.Phase {
		case FileWaiting:
			v.Text = "等待对方接收  ·  " + b.title() + "  ·  " + FileSize(v.Total)
		case FileIncoming:
			v.Text = "收到请求  ·  " + b.title() + "  ·  " + FileSize(v.Total)
		case FileSending, FileReceiving:
			action := "发送"
			if v.Phase == FileReceiving {
				action = "接收"
			}
			v.Text = fmt.Sprintf("%s中  %d%%   ·   %s / %s   ·   %s", action, v.Percent(), FileSize(v.Bytes), FileSize(v.Total), b.title())
		}
		f.view.Store(&v)
		last = time.Now()
	}
	write := func(kind byte, id int32, data []byte) bool {
		if f.ctx.Err() != nil {
			return false
		}
		header := (Frame{kind, id, int32(len(data))}).Bytes()
		packet := make([]byte, len(header)+len(data))
		copy(packet, header[:])
		copy(packet[9:], data)
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		if n, err := conn.Write(packet); err != nil || n != len(packet) {
			stop()
			return false
		}
		return true
	}
	finish := func(phase FilePhase, message, folder string) {
		b.close()
		b = batch{FileStatus: FileStatus{Phase: phase, Text: message, Folder: folder}}
		publish(true)
	}
	cancel := func(reason string) {
		if b.Active() {
			write(fileStop, b.ID, nil)
		}
		finish(FileFailed, reason, "")
	}
	accept := func() {
		var d *download
		var err error
		if b.Desktop {
			d, err = newDesktopDownload(f.Desktop, b.files)
		} else {
			d, err = newDownload(f.inbox, b.files)
		}
		if err != nil {
			cancel(err.Error())
			return
		}
		b.down = d
		b.Phase = FileReceiving
		b.expiry = time.Now().Add(stallWait)
		write(fileAccept, b.ID, nil)
		publish(true)
	}
	sendBlock := func(size int) {
		var buf [fileBlockSize]byte
		n, err := b.up.read(buf[:size])
		if err == io.EOF {
			b.sealed = true
			write(fileSeal, b.ID, b.digest.Sum(nil))
			return
		}
		if err != nil {
			cancel(errLocal.Error())
			return
		}
		b.digest.Write(buf[:n])
		if !write(fileBlock, b.ID, buf[:n]) {
			return
		}
		b.Bytes += int64(n)
		b.outstanding++
		publish(false)
	}
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for f.ctx.Err() == nil {
		var e fileEvent
		var local bool
		// Never queue a whole file into the TLS socket. Bound in-flight
		// data and service incoming control and acknowledgements first.
		select {
		case <-f.ctx.Done():
			return
		case e = <-f.control:
			local = true
		case e = <-f.events:
		case now := <-timer.C:
			if b.Active() && now.After(b.expiry) {
				cancel("传输超时，请重新拖入文件")
			}
			continue
		default:
			if b.Phase == FileSending && !b.sealed {
				if limit, size := f.limits(); b.outstanding < limit {
					sendBlock(size)
					continue
				}
			}
			select {
			case <-f.ctx.Done():
				return
			case e = <-f.control:
				local = true
			case e = <-f.events:
			case now := <-timer.C:
				if b.Active() && now.After(b.expiry) {
					cancel("传输超时，请重新拖入文件")
				}
				continue
			}
		}
		if f.ctx.Err() != nil {
			return
		}
		if local {
			switch e.kind {
			case DragReturn:
				conn.SetWriteDeadline(time.Now().Add(time.Second))
				if n, err := conn.Write(e.data); err != nil || n != 9 {
					stop()
					return
				}
			case fileOffer, edgeOffer:
				if b.Active() {
					continue
				}
				list, sources, err := inspectDrop(e.paths)
				if err != nil {
					finish(FileFailed, err.Error(), "")
					continue
				}
				meta, err := json.Marshal(list)
				if err != nil || len(meta) > fileBlockSize {
					finish(FileFailed, errNames.Error(), "")
					continue
				}
				b.begin(f.next, list, FileWaiting)
				f.next += 2
				b.up.sources = sources
				b.Desktop = e.kind == edgeOffer
				write(e.kind, b.ID, meta)
				publish(true)
			case fileStop:
				if b.Active() && b.ID == e.id {
					cancel("已取消文件传输")
				}
			case fileAccept:
				if b.Phase != FileIncoming || b.ID != e.id {
					continue
				}
				if b.Desktop {
					f.AllowDesktop(true)
				}
				accept()
			}
			continue
		}
		if e.kind == fileOffer || e.kind == edgeOffer {
			var list []FileInfo
			if b.Active() || e.id <= lastOffer || e.id%2 == f.next%2 || !utf8.Valid(e.data) || json.Unmarshal(e.data, &list) != nil {
				write(fileStop, e.id, nil)
				continue
			}
			if _, err := validateBatch(list); err != nil {
				write(fileStop, e.id, nil)
				continue
			}
			lastOffer = e.id
			b.begin(e.id, list, FileIncoming)
			b.Desktop = e.kind == edgeOffer
			if b.Desktop && f.DesktopAllowed() {
				accept()
				continue
			}
			publish(true)
			continue
		}
		if !b.Active() || e.id != b.ID {
			continue
		}
		b.expiry = time.Now().Add(stallWait)
		switch {
		case e.kind == fileStop:
			finish(FileFailed, "对方拒绝、取消或暂时无法传输", "")
		case e.kind == fileAccept && b.Phase == FileWaiting:
			b.Phase = FileSending
			publish(true)
		case e.kind == fileAck && b.Phase == FileSending && b.outstanding > 0:
			b.outstanding--
		case e.kind == fileBlock && b.Phase == FileReceiving:
			if int64(len(e.data)) > b.Total-b.Bytes || b.down.write(e.data) != nil {
				cancel(errStore.Error())
				continue
			}
			b.digest.Write(e.data)
			b.Bytes += int64(len(e.data))
			write(fileAck, b.ID, nil)
			publish(false)
		case e.kind == fileSeal && b.Phase == FileReceiving:
			if b.Bytes != b.Total || !bytes.Equal(e.data, b.digest.Sum(nil)) {
				cancel("文件校验未通过，已丢弃本批内容")
				continue
			}
			if f.ctx.Err() != nil {
				return
			}
			if b.down.finish() != nil {
				cancel(errStore.Error())
				continue
			}
			write(fileSaved, b.ID, nil)
			if b.Desktop {
				finish(FileComplete, "已保存到桌面  ·  "+b.title(), f.Desktop)
			} else {
				finish(FileComplete, "已保存到 下载 / LinkDesk  ·  "+b.title(), b.down.dir)
			}
		case e.kind == fileSaved && b.Phase == FileSending && b.sealed && b.outstanding == 0:
			finish(FileComplete, "对方已保存  ·  "+b.title(), "")
		default:
			cancel("传输状态异常，请重试")
		}
	}
}
