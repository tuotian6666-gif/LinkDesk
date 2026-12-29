package link

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

type fakeBoard struct {
	seq                   uint64
	text                  string
	checks, reads, writes int
	busy                  bool
}

func (b *fakeBoard) Sequence() uint64         { b.checks++; return b.seq }
func (b *fakeBoard) ReadText() (string, bool) { b.reads++; return b.text, !b.busy }
func (b *fakeBoard) WriteText(s string) bool {
	if b.busy {
		return false
	}
	b.writes++
	b.copy(s)
	return true
}
func (b *fakeBoard) copy(s string) { b.seq++; b.text = s }
func deliver(t *testing.T, b *Clipboard, p []byte) {
	t.Helper()
	r := bytes.NewReader(p)
	f, e := Read(r)
	if e != nil || b.handle(f, r) != nil || r.Len() != 0 {
		t.Fatal("invalid clipboard packet")
	}
}
func enableBoth(t *testing.T, a, b *Clipboard) {
	t.Helper()
	a.Toggle()
	b.Toggle()
	deliver(t, a, b.next())
	deliver(t, b, a.next())
}
func TestClipboardConsentAndReenable(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := NewClipboard(ctx, false), NewClipboard(ctx, true)
	w, m := &fakeBoard{text: "existing W"}, &fakeBoard{text: "existing M"}
	a.Poll(w)
	b.Poll(m)
	a.Toggle()
	deliver(t, b, a.next())
	a.Poll(w)
	b.Poll(m)
	if w.checks != 0 || m.checks != 0 {
		t.Fatal("clipboard accessed without consent")
	}
	b.Toggle()
	deliver(t, a, b.next())
	a.Poll(w)
	b.Poll(m)
	if w.reads != 0 || m.reads != 0 || a.next() != nil || b.next() != nil {
		t.Fatal("initial content shared")
	}
	w.copy("old session")
	a.Poll(w)
	stale := a.next()
	b.Toggle()
	deliver(t, a, b.next())
	b.Toggle()
	deliver(t, a, b.next())
	deliver(t, b, stale)
	b.Poll(m)
	if m.writes != 0 {
		t.Fatal("stale data overwrote clipboard")
	}
	a.Poll(w)
	cancel()
	n := w.checks
	w.copy("after closing")
	a.Poll(w)
	if w.checks != n || a.next() != nil {
		t.Fatal("still active after closing")
	}
}
func TestClipboardConflictAndEcho(t *testing.T) {
	a, b := NewClipboard(t.Context(), false), NewClipboard(t.Context(), true)
	w, m := &fakeBoard{}, &fakeBoard{}
	enableBoth(t, a, b)
	a.Poll(w)
	b.Poll(m)
	w.copy("windows")
	m.copy("mac")
	a.Poll(w)
	b.Poll(m)
	wp, mp := a.next(), b.next()
	deliver(t, a, mp)
	deliver(t, b, wp)
	for range 5 {
		a.Poll(w)
		b.Poll(m)
	}
	if w.text != "mac" || m.text != w.text || w.writes != 1 || m.writes != 0 || a.next() != nil || b.next() != nil {
		t.Fatal("conflicting simultaneous changes or echo")
	}
	m.copy("new")
	m.busy = true
	b.Poll(m)
	if b.next() != nil {
		t.Fatal("read during contention")
	}
	m.busy = false
	b.Poll(m)
	deliver(t, a, b.next())
	w.busy = true
	a.Poll(w)
	w.busy = false
	a.Poll(w)
	if w.text != "new" {
		t.Fatal("write not retried")
	}
}
func TestClipboardValidation(t *testing.T) {
	if !validText(strings.Repeat("x", MaxClipboard)) {
		t.Fatal("limit rejected")
	}
	b := NewClipboard(t.Context(), false)
	for _, s := range []string{"", "abc\x00def", "\xff", strings.Repeat("x", MaxClipboard+1)} {
		if validText(s) {
			t.Fatal("bad content accepted")
		}
	}
	for _, f := range []Frame{{clipOffer, -1, 0}, {clipOffer, 1, 2}, {clipText, 0, 1}, {clipText, -1, 1}, {clipText, MaxClipboard + 1, 1}, {clipText, 13, 1}, {clipText, 10, 0}} {
		if b.handle(f, bytes.NewReader(nil)) == nil {
			t.Fatal("invalid length or incomplete text accepted")
		}
	}
	payload := make([]byte, 9)
	binary.BigEndian.PutUint64(payload, 3)
	payload[8] = 255
	if b.handle(Frame{clipText, 1, 1}, bytes.NewReader(payload)) == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	var unsupported *Clipboard
	if unsupported.handle(Frame{clipOffer, 1, 0}, bytes.NewReader(nil)) == nil {
		t.Fatal("legacy accepted clipboard")
	}
}
func TestClipboardPairedTLS(t *testing.T) {
	c, s := pair(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := NewClipboard(ctx, false), NewClipboard(ctx, true)
	w, m := &fakeBoard{}, &fakeBoard{}
	sink := mock{make(chan Frame, 20)}
	in := make(chan Frame, 10)
	go a.Run(c, cancel)
	go b.Run(s, cancel)
	go SendSession(ctx, c, in, func(int32) {}, nil, a)
	go ReceiveSession(s, sink, b)
	wait := func(f func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !f() {
			if time.Now().After(deadline) || ctx.Err() != nil {
				t.Fatal("TLS clipboard timeout")
			}
			time.Sleep(time.Millisecond)
		}
	}
	a.Toggle()
	b.Toggle()
	wait(func() bool { _, x := a.State(); _, y := b.State(); return x && y })
	a.Poll(w)
	b.Poll(m)
	in <- Frame{Enter, 1, 5000}
	w.copy("邻键 🖱️\n第一行\n第二行")
	a.Poll(w)
	in <- Frame{Motion, 1, 3}
	wait(func() bool { b.Poll(m); return m.text == w.text })
	sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 24, 449}, Frame{Motion, 25, 452})
	m.copy(strings.Repeat("z", MaxClipboard))
	b.Poll(m)
	in <- Frame{Kind: Ping}
	wait(func() bool { a.Poll(w); return m.text == w.text })
	in <- Frame{Button, 0, 1}
	in <- Frame{Button, 0, 0}
	sink.expect(t, Frame{Button, 0, 1}, Frame{Button, 0, 0})
	if w.writes != 1 || m.writes != 1 {
		t.Fatal("clipboard echo")
	}
	a.Toggle()
	wait(func() bool { _, ready := b.State(); return !ready })
	if _, ready := a.State(); ready {
		t.Fatal("toggle did not revoke")
	}
}
func TestVersion2StillNegotiates(t *testing.T) {
	for _, clientOld := range []bool{true, false} {
		server, err := ServerTLS()
		if err != nil {
			t.Fatal(err)
		}
		client := ClientTLS()
		if clientOld {
			client.NextProtos = []string{Previous, Legacy}
		} else {
			server.NextProtos = []string{Previous, Legacy}
		}
		l, r := net.Pipe()
		c, s := tls.Client(l, client), tls.Server(r, server)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		done := make(chan error, 1)
		go func() { done <- s.HandshakeContext(ctx) }()
		if c.HandshakeContext(ctx) != nil || <-done != nil || c.ConnectionState().NegotiatedProtocol != Previous {
			t.Fatal("v2 compatibility")
		}
		l.Close()
		r.Close()
		cancel()
	}
}
