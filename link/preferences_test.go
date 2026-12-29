package link

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitPrefs(t *testing.T, s *PreferenceSync, want PreferenceUpdate) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		if v, ok := s.Poll(); ok {
			if v != want {
				t.Fatalf("got %+v want %+v", v, want)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("missing settings")
}
func TestPreferencesPairedTLSAndLocalConsent(t *testing.T) {
	p := testFiles(t)
	u := PreferenceUpdate{Preferences: Preferences{Layout: Layout{Above, -70}, Edge: true, Quick: true, Auto: true, Hot: Shortcut{true, 0x58, 0}}, Revision: 1}
	if !p.wp.Send(u) {
		t.Fatal("initial sync")
	}
	waitPrefs(t, p.mp, u)
	for until := time.Now().Add(time.Second); p.wp.Display() != (Display{1440, 900}); {
		if time.Now().After(until) {
			t.Fatal("missing display")
		}
		time.Sleep(time.Millisecond)
	}
	p.input <- Frame{Enter, 1, 5000}
	p.input <- Frame{Motion, 8, 4}
	p.a.Drop([]string{temporaryFile(t, "ask.txt", []byte("hello"))})
	pending := fileWait(t, p.b, FileIncoming)
	u.Layout = Layout{Left, 35}
	u.Edge, u.Quick, u.Swap, u.Shake, u.Reverse, u.Auto = false, false, true, true, true, false
	u.Hot = Shortcut{false, 516, 15}
	if !p.mp.Send(u) {
		t.Fatal("edit refused")
	}
	waitPrefs(t, p.wp, u)
	u.Revision++
	u.Result = SessionOnly
	if !p.wp.Send(u) {
		t.Fatal("reply refused")
	}
	waitPrefs(t, p.mp, u)
	p.sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 24, 449}, Frame{Motion, 32, 453})
	for _, b := range []*Clipboard{p.w, p.m} {
		if on, ready := b.State(); on || ready {
			t.Fatal("edited clipboard")
		}
	}
	if p.a.DesktopAllowed() || p.b.DesktopAllowed() || p.b.Status() != pending {
		t.Fatal("edited file permissions")
	}
	if _, e := os.Stat(p.b.inbox); !os.IsNotExist(e) {
		t.Fatal("saved before local acceptance")
	}
	p.b.Cancel(pending.ID)
	fileWait(t, p.a, FileFailed)
	p.stop()
	if p.mp.Send(u) || p.wp.Send(u) {
		t.Fatal("disconnected session accepted updates")
	}
}
func TestPreferencesRejectUnexpectedInput(t *testing.T) {
	s := NewPreferenceSync(t.Context(), Protocol, false)
	h := Frame{preferenceEdit, 1, 7}
	b := []byte{1, 0, 127, 0, 0x58, 0, 0}
	for _, tc := range []struct {
		index int
		value byte
	}{{0, 2}, {1, 71}, {2, 128}, {3, 8}, {4, 0x1d}, {5, 7}, {5, 16}, {6, 1}} {
		buf := bytes.Clone(b)
		buf[tc.index] = tc.value
		if s.handle(h, bytes.NewReader(buf)) == nil {
			t.Fatal(tc)
		}
	}
	for _, bad := range []Frame{{preferenceSnapshot, 1, 7}, {preferenceEdit, 0, 7}, {preferenceEdit, 1, 8}, {clipOffer, 1, 7}, {fileAccept, 1, 7}} {
		if s.handle(bad, bytes.NewReader(b)) == nil {
			t.Fatal(bad)
		}
	}
	if s.handle(h, bytes.NewReader(b[:5])) == nil {
		t.Fatal("short payload")
	}
	if _, ok := s.Poll(); ok {
		t.Fatal("invalid settings applied")
	}
	if s.setDisplay(Frame{displaySize, 0, 1440}) || s.setDisplay(Frame{displaySize, 120000, 1440}) {
		t.Fatal("bad display")
	}
	if s.handle(h, bytes.NewReader(b)) != nil {
		t.Fatal("valid preferences failed")
	}
}
func TestPreferencesOlderPeers(t *testing.T) {
	for _, proto := range []string{Legacy, Previous, ClipboardProtocol, FileProtocol} {
		if NewPreferenceSync(t.Context(), proto, true) != nil || SupportsFiles(proto) != (proto == FileProtocol) {
			t.Fatal(proto)
		}
	}
	for _, oldClient := range []bool{false, true} {
		l, r := net.Pipe()
		client := ClientTLS()
		server, e := ServerTLS()
		if e != nil {
			t.Fatal(e)
		}
		legacy := []string{FileProtocol, ClipboardProtocol, Previous, Legacy}
		if oldClient {
			client.NextProtos = legacy
		} else {
			server.NextProtos = legacy
		}
		c, s := tls.Client(l, client), tls.Server(r, server)
		ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
		ch := make(chan error, 1)
		go func() { ch <- s.HandshakeContext(ctx) }()
		if c.HandshakeContext(ctx) != nil || <-ch != nil || c.ConnectionState().NegotiatedProtocol != FileProtocol {
			t.Fatal("v4 fallback")
		}
		stop()
		l.Close()
		r.Close()
	}
}
func TestDesktopRequiresLocalAcceptance(t *testing.T) {
	p := testFiles(t)
	base := t.TempDir()
	p.b.Desktop = base
	name := filepath.Join(base, "keep.txt")
	if os.WriteFile(name, []byte("old"), 0600) != nil {
		t.Fatal("setup")
	}
	src := temporaryFile(t, "keep.txt", []byte("new"))
	if !p.a.DropDesktop([]string{src}) {
		t.Fatal("drop")
	}
	v := fileWait(t, p.b, FileIncoming)
	if !v.Desktop || p.b.DesktopAllowed() {
		t.Fatal("not gated")
	}
	p.b.Accept(v.ID)
	fileWait(t, p.b, FileComplete)
	fileWait(t, p.a, FileComplete)
	for path, want := range map[string]string{name: "old", filepath.Join(base, "keep (2).txt"): "new"} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatal(path, err)
		}
	}
	if !p.b.DesktopAllowed() || p.a.DesktopAllowed() {
		t.Fatal("wrong receiver")
	}
	if NewFiles(t.Context(), true, base).DesktopAllowed() {
		t.Fatal("authorization persisted")
	}
}
func TestHandoffLimitsAndBurst(t *testing.T) {
	f := NewFiles(t.Context(), false, "")
	if n, size := f.limits(); n*size != 128<<10 {
		t.Fatal(n, size)
	}
	f.prioritizeInput()
	if n, size := f.limits(); n*size != 8<<10 {
		t.Fatal(n, size)
	}
	f.priorityUntil.Store(0)
	if n, size := f.limits(); n*size != 128<<10 {
		t.Fatal(n, size)
	}
}
