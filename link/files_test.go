package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type filePair struct {
	a, b   *Files
	input  chan Frame
	sink   mock
	w, m   *Clipboard
	wp, mp *PreferenceSync
	stop   context.CancelFunc
}

func testFiles(t *testing.T) *filePair {
	t.Helper()
	c, s := pair(t, true)
	if !SupportsFiles(c.ConnectionState().NegotiatedProtocol) {
		t.Fatal("file protocol required")
	}
	ctx, stop := context.WithCancel(t.Context())
	p := &filePair{
		a:     NewFiles(ctx, false, filepath.Join(t.TempDir(), "Windows")),
		b:     NewFiles(ctx, true, filepath.Join(t.TempDir(), "Mac")),
		input: make(chan Frame, 50), sink: mock{make(chan Frame, 50)},
		w: NewClipboard(ctx, false), m: NewClipboard(ctx, true), stop: stop,
		wp: NewPreferenceSync(ctx, Protocol, false), mp: NewPreferenceSync(ctx, Protocol, true),
	}
	go p.wp.Run(c, stop)
	go p.mp.Run(s, stop)
	go p.w.Run(c, stop)
	go p.m.Run(s, stop)
	go p.a.Run(c, stop)
	go p.b.Run(s, stop)
	go func() { defer stop(); SendDesktop(ctx, c, p.input, func(int32) {}, nil, p.w, p.a, p.wp) }()
	go func() { defer stop(); ReceiveDesktop(s, p.sink, p.m, p.b, p.mp) }()
	t.Cleanup(func() {
		stop()
		for _, f := range []*Files{p.a, p.b} {
			select {
			case <-f.Closed():
			case <-time.After(2 * time.Second):
				t.Error("file worker still running")
			}
		}
	})
	return p
}
func fileWait(t *testing.T, f *Files, phase FilePhase) FileStatus {
	t.Helper()
	end := time.Now().Add(6 * time.Second)
	for time.Now().Before(end) && f.ctx.Err() == nil {
		v := f.Status()
		if v.Phase == phase {
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("expected phase %d, got %+v, ctx %v", phase, f.Status(), f.ctx.Err())
	return FileStatus{}
}
func temporaryFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestFilesBothDirectionsTLS(t *testing.T) {
	p := testFiles(t)
	data := [][]byte{nil, []byte("你好，邻键 🖥️\n"), bytes.Repeat([]byte{0, 255, 3, 4, 5}, 240003), nil}
	names := []string{"空.txt", "名字 📎.md", "样本.bin", "final.empty"}
	var paths []string
	for i, n := range names {
		paths = append(paths, temporaryFile(t, n, data[i]))
	}
	var first string
	for i := range 3 {
		a, b := p.a, p.b
		if i == 1 {
			a, b = b, a
		}
		if !a.Drop(paths) {
			t.Fatal("drop refused")
		}
		request := fileWait(t, b, FileIncoming)
		if request.Action() != "查看请求" || !strings.Contains(request.Details, names[1]) || strings.Contains(request.Details, filepath.Dir(paths[0])) {
			t.Fatal("bad request")
		}
		if i < 2 {
			if _, e := os.Stat(b.inbox); !os.IsNotExist(e) {
				t.Fatal("saved before consent")
			}
		}
		if !b.Accept(request.ID) {
			t.Fatal("accept refused")
		}
		got := fileWait(t, b, FileComplete)
		fileWait(t, a, FileComplete)
		if got.Action() != "打开文件夹" || got.Folder == first || filepath.Dir(got.Folder) != b.inbox {
			t.Fatal(got)
		}
		if i == 0 {
			first = got.Folder
		}
		for j, name := range names {
			actual, err := os.ReadFile(filepath.Join(got.Folder, name))
			if err != nil || !bytes.Equal(actual, data[j]) {
				t.Fatal(j, err)
			}
		}
		entries, e := os.ReadDir(got.Folder)
		if e != nil || len(entries) != len(names) {
			t.Fatal("leftover parts")
		}
	}
}
func TestFilesDeclineCancelAndStaleConsent(t *testing.T) {
	p := testFiles(t)
	path := temporaryFile(t, "空文件", nil)
	p.a.Drop([]string{path})
	first := fileWait(t, p.b, FileIncoming)
	p.b.Cancel(first.ID)
	fileWait(t, p.a, FileFailed)
	fileWait(t, p.b, FileFailed)
	p.a.Drop([]string{path})
	second := fileWait(t, p.b, FileIncoming)
	if first.ID == second.ID {
		t.Fatal("reused ID")
	}
	p.b.Accept(first.ID)
	p.a.Cancel(second.ID)
	fileWait(t, p.a, FileFailed)
	fileWait(t, p.b, FileFailed)
	if _, e := os.Stat(p.b.inbox); !os.IsNotExist(e) {
		t.Fatal("received after decline")
	}
	p.b.Drop([]string{path})
	p.a.Accept(fileWait(t, p.a, FileIncoming).ID)
	fileWait(t, p.b, FileComplete)
}
func TestFilesChangedBeforeAccept(t *testing.T) {
	p := testFiles(t)
	path := temporaryFile(t, "change.txt", []byte("original"))
	p.a.Drop([]string{path})
	s := fileWait(t, p.b, FileIncoming)
	if err := os.WriteFile(path, []byte("updated"), 0600); err != nil {
		t.Fatal(err)
	}
	p.b.Accept(s.ID)
	fileWait(t, p.b, FileFailed)
	fileWait(t, p.a, FileFailed)
	if list, e := os.ReadDir(p.b.inbox); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
}
func TestFilesWithInputAndClipboard(t *testing.T) {
	p := testFiles(t)
	p.w.Toggle()
	p.m.Toggle()
	for until := time.Now().Add(3 * time.Second); ; {
		_, a := p.w.State()
		_, b := p.m.State()
		if a && b {
			break
		}
		if time.Now().After(until) {
			t.Fatal("no clipboard agreement")
		}
		time.Sleep(time.Millisecond)
	}
	w, m := &fakeBoard{}, &fakeBoard{}
	p.w.Poll(w)
	p.m.Poll(m)
	data := bytes.Repeat([]byte("LinkDesk"), 1<<20)
	p.b.Drop([]string{temporaryFile(t, "big.bin", data)})
	v := fileWait(t, p.a, FileIncoming)
	p.a.Accept(v.ID)
	fileWait(t, p.a, FileReceiving)
	p.input <- Frame{Enter, 1, 5000}
	p.input <- Frame{Motion, 30, -9}
	p.input <- Frame{Button, 1, 1}
	p.input <- Frame{Button, 1, 0}
	m.copy("传输中复制 ✅")
	p.m.Poll(m)
	p.sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 24, 449}, Frame{Motion, 54, 440}, Frame{Button, 1, 1}, Frame{Button, 1, 0})
	for until := time.Now().Add(3 * time.Second); ; {
		p.w.Poll(w)
		if w.text == m.text {
			break
		}
		if time.Now().After(until) {
			t.Fatal("clipboard stalled")
		}
		time.Sleep(time.Millisecond)
	}
	got := fileWait(t, p.a, FileComplete)
	fileWait(t, p.b, FileComplete)
	b, e := os.ReadFile(filepath.Join(got.Folder, "big.bin"))
	if e != nil || !bytes.Equal(b, data) {
		t.Fatal("mixed stream")
	}
}
func TestFilesNamesSizeAndLimits(t *testing.T) {
	for _, n := range []string{"", "..", "../a", `D:\a`, "CON.txt", "nul", "lpt1.PNG", "aux .png", "a:b", "a/b", `..\bad`, ".hidden", "trail.", "file ", "a\nb", "a\u202eb", "a\x00b", strings.Repeat("z", 221)} {
		if _, e := validateBatch([]FileInfo{{n, 1}}); e == nil {
			t.Fatal(n)
		}
	}
	for _, l := range [][]FileInfo{nil, {{"a", 1}, {"A", 1}}, {{"x", -1}}, {{"a", MaxBatch}, {"b", 1}}, make([]FileInfo, MaxFiles+1)} {
		if _, e := validateBatch(l); e == nil {
			t.Fatal("invalid batch", l)
		}
	}
	if total, e := validateBatch([]FileInfo{{"临界值.bin", MaxBatch}}); e != nil || total != MaxBatch {
		t.Fatal(total, e)
	}
	if _, _, e := inspectDrop([]string{t.TempDir()}); e == nil {
		t.Fatal("directory accepted")
	}
	if _, _, e := inspectDrop([]string{"relative"}); e == nil {
		t.Fatal("relative source")
	}
}
func TestFilesNoOverwrite(t *testing.T) {
	d, e := newDownload(t.TempDir(), []FileInfo{{"keep", 3}})
	if e != nil {
		t.Fatal(e)
	}
	defer d.discard()
	p := filepath.Join(d.dir, "keep")
	if os.WriteFile(p, []byte("original"), 0600) != nil || d.write([]byte("new")) != nil {
		t.Fatal("setup")
	}
	if d.finish() == nil {
		t.Fatal("overwrote file")
	}
	d.discard()
	if b, e := os.ReadFile(p); e != nil || string(b) != "original" {
		t.Fatal(e)
	}
}
func TestFilesMalformedFramesAndOldVersions(t *testing.T) {
	f := NewFiles(t.Context(), false, t.TempDir())
	for _, h := range []Frame{{fileBlock, 1, -1}, {fileOffer, 1, fileBlockSize + 1}, {fileAccept, 1, 4}, {fileAck, 0, 0}, {fileSeal, 1, 2}, {fileSaved, -1, 0}, {fileBlock, 1, 16}} {
		if f.handle(h, bytes.NewReader(nil)) == nil {
			t.Fatal(h)
		}
	}
	var unsupported *Files
	if unsupported.handle(Frame{fileOffer, 1, 2}, strings.NewReader("[]")) == nil {
		t.Fatal("v3 accepted files")
	}
	for _, clientOld := range []bool{false, true} {
		client := ClientTLS()
		server, e := ServerTLS()
		if e != nil {
			t.Fatal(e)
		}
		if clientOld {
			client.NextProtos = []string{ClipboardProtocol, Previous, Legacy}
		} else {
			server.NextProtos = []string{ClipboardProtocol, Previous, Legacy}
		}
		l, r := net.Pipe()
		c, s := tls.Client(l, client), tls.Server(r, server)
		ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
		done := make(chan error, 1)
		go func() { done <- s.HandshakeContext(ctx) }()
		if c.HandshakeContext(ctx) != nil || <-done != nil || c.ConnectionState().NegotiatedProtocol != ClipboardProtocol || !SupportsClipboard(ClipboardProtocol) || SupportsClipboard(Previous) {
			t.Fatal("clipboard compatibility")
		}
		stop()
		l.Close()
		r.Close()
	}
}

func TestFilesInterruptedAndIncorrectDigest(t *testing.T) {
	for _, scenario := range []string{"digest", "disconnect", "cancel", "too much", "before consent"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			go io.Copy(io.Discard, b)
			f := NewFiles(ctx, true, filepath.Join(t.TempDir(), "receive"))
			go f.Run(a, stop)
			inject := func(k byte, x []byte) {
				if e := f.handle(Frame{k, 1, int32(len(x))}, bytes.NewReader(x)); e != nil {
					t.Fatal(e)
				}
			}
			meta, _ := json.Marshal([]FileInfo{{"test.bin", 5}})
			inject(fileOffer, meta)
			fileWait(t, f, FileIncoming)
			if scenario != "before consent" {
				f.Accept(1)
				fileWait(t, f, FileReceiving)
			}
			inject(fileBlock, []byte("data"))
			switch scenario {
			case "digest":
				inject(fileBlock, []byte("!"))
				inject(fileSeal, make([]byte, sha256.Size))
			case "disconnect":
				stop()
			case "cancel":
				f.Cancel(1)
			case "too much":
				inject(fileBlock, []byte("!!"))
			}
			if scenario != "disconnect" {
				fileWait(t, f, FileFailed)
			}
			stop()
			select {
			case <-f.Closed():
			case <-time.After(time.Second):
				t.Fatal("worker stuck")
			}
			list, e := os.ReadDir(f.inbox)
			if len(list) > 0 || e != nil && !os.IsNotExist(e) {
				t.Fatal("incomplete file published", list, e)
			}
		})
	}
}
