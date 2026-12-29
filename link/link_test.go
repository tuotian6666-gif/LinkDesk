package link

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"
)

func loopback(t *testing.T) (*tls.Conn, *tls.Conn) {
	t.Helper()
	config, err := ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	raw, err := net.DialTimeout("tcp4", l.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close(); s.Close() })
	return tls.Client(raw, ClientTLS()), tls.Server(s, config)
}
func pair(t *testing.T, accept bool) (*tls.Conn, *tls.Conn) {
	t.Helper()
	client, server := loopback(t)
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	done := make(chan error, 1)
	codes := make(chan string, 2)
	ask := func(_ context.Context, code string) bool { codes <- code; return true }
	go func() {
		err := Pair(ctx, server, true, func(ctx context.Context, s string) bool { ask(ctx, s); return accept })
		if err != nil {
			server.Close()
		}
		done <- err
	}()
	e := Pair(ctx, client, false, ask)
	serverErr := <-done
	if (serverErr == nil) != accept || (e == nil) != accept {
		t.Fatalf("server %v, client %v, want acceptance %v", serverErr, e, accept)
	}
	if accept {
		a, b := <-codes, <-codes
		if a != b || len(a) != 10 {
			t.Fatal("comparison codes differ")
		}
		if client.ConnectionState().Version != tls.VersionTLS13 {
			t.Fatal("expected TLS 1.3")
		}
	}
	return client, server
}

type mock struct{ events chan Frame }

func (s mock) Size() (int32, int32) { return 1440, 900 }
func (s mock) Active(v bool) {
	if v {
		s.events <- Frame{Kind: Enter}
	} else {
		s.events <- Frame{Kind: Leave}
	}
}
func (s mock) Move(x, y, dx, dy int32) { s.events <- Frame{Motion, x, y} }
func (s mock) Wheel(x, y int32)        { s.events <- Frame{Scroll, x, y} }
func (s mock) Click(i int32, v bool)   { s.events <- Frame{Button, i, bit(v)} }
func (s mock) Type(i int32, v, r bool) { s.events <- Frame{Key, i, bit(v) + bit(r)} }
func bit(b bool) int32 {
	if b {
		return 1
	}
	return 0
}
func (s mock) expect(t *testing.T, fs ...Frame) {
	t.Helper()
	for _, f := range fs {
		select {
		case got := <-s.events:
			if got != f {
				t.Fatalf("got %v want %v", got, f)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %v", f)
		}
	}
}
func TestTLSDesktopRoundtripAndRelease(t *testing.T) {
	c, s := pair(t, true)
	sink := mock{make(chan Frame, 20)}
	rx := make(chan error, 1)
	go func() { rx <- Receive(s, sink) }()
	back := make(chan int32, 1)
	q := make(chan Frame, 10)
	sent := make(chan struct{})
	go func() { Send(t.Context(), c, q, func(y int32) { back <- y }); close(sent) }()
	q <- Frame{Key, 53, 1} // input before Enter must be ignored
	q <- Frame{Enter, 1, 5000}
	q <- Frame{Motion, 10, 1}
	q <- Frame{Scroll, -120, 240}
	q <- Frame{Motion, -60, 0}
	sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 24, 449}, Frame{Motion, 34, 450}, Frame{Scroll, -120, 240}, Frame{Kind: Leave})
	select {
	case y := <-back:
		if y != 5006 {
			t.Fatal(y)
		}
	case <-time.After(time.Second):
		t.Fatal("no edge return")
	}
	q <- Frame{Enter, -1, 0}
	q <- Frame{Key, 55, 1}
	q <- Frame{Key, 8, 1}
	q <- Frame{Key, 8, 1}
	q <- Frame{Button, 0, 1}
	q <- Frame{Motion, 200, -300}
	sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 1415, 0}, Frame{Key, 55, 1}, Frame{Key, 8, 1}, Frame{Key, 8, 2}, Frame{Button, 0, 1}, Frame{Motion, 1439, 0})
	time.Sleep(450 * time.Millisecond)
	c.NetConn().Close()
	sink.expect(t, Frame{Button, 0, 0}, Frame{Key, 8, 0}, Frame{Key, 55, 0}, Frame{Kind: Leave})
	if err := <-rx; err == nil {
		t.Fatal("unreported disconnect")
	}
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Fatal("sender blocked")
	}
}
func TestReject(t *testing.T) { pair(t, false) }
func TestCancelAfterOneConfirmation(t *testing.T) {
	c, s := loopback(t)
	done := make(chan error, 1)
	waiting := make(chan struct{})
	go func() {
		done <- Pair(t.Context(), s, true, func(ctx context.Context, _ string) bool {
			close(waiting)
			<-ctx.Done()
			return false
		})
	}()
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := swap(c, false, Hello); err != nil {
		t.Fatal(err)
	}
	<-waiting
	if err := (Frame{Kind: Accepted}).Write(c); err != nil {
		t.Fatal(err)
	}
	c.Close()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("canceled request accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("pending confirmation not canceled")
	}
}
func TestNoInputWithoutLocalConfirmation(t *testing.T) {
	c, s := loopback(t)
	ch := make(chan error, 1)
	go func() { ch <- Pair(t.Context(), s, true, func(context.Context, string) bool { return true }) }()
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := swap(c, false, Hello); err != nil {
		t.Fatal(err)
	}
	if err := (Frame{Enter, 1, 0}).Write(c); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ch:
		if err == nil {
			t.Fatal("early enter allowed")
		}
	case <-time.After(time.Second):
		t.Fatal("no rejection")
	}
}
func TestHeartbeatTimeout(t *testing.T) {
	c, s := pair(t, true)
	done := make(chan struct{})
	go func() { Send(t.Context(), c, make(chan Frame), func(int32) {}); close(done) }()
	f, e := Read(s)
	if e != nil || f.Kind != Ping {
		t.Fatal(f, e)
	}
	select {
	case <-done:
	case <-time.After(Timeout + time.Second):
		t.Fatal("connection did not fail closed")
	}
}
func TestMotionLimitsAndInvalidInput(t *testing.T) {
	sink := mock{make(chan Frame, 50)}
	r := Receiver{Sink: sink}
	for _, side := range []int32{1, -1, 2, -2} {
		r.Apply(Frame{Enter, side, 10000})
		f, _ := r.Apply(Frame{Motion, -3000 * side, 1})
		if (f.Kind == Return) != (side == 1 || side == -1) {
			t.Fatal(side, f)
		}
		r.Release()
	}
	r.Apply(Frame{Enter, 1, 5000})
	for _, f := range []Frame{{Button, -1, 1}, {Button, 5, 0}, {Key, 128, 1}, {Key, 0, 2}, {Motion, 1 << 30, 0}, {Enter, 0, 0}, {Enter, 1, 10001}, {Pong, 0, 0}} {
		if _, e := r.Apply(f); e == nil {
			t.Fatal(f)
		}
	}
}
func TestKeyMapping(t *testing.T) {
	for sc, want := range map[int32]int32{0x1d: 55, 0x11d: 54, 0x15b: 59, 0x2e: 8, 0x2f: 9, 0x148: 126, 0x1e: 0, 0x39: 49, 0x1c: 36, 0x138: 61} {
		if v, ok := Translate(sc, true); !ok || v != want {
			t.Fatal(sc, v)
		}
	}
	if v, _ := Translate(0x1d, false); v != 59 {
		t.Fatal(v)
	}
	if _, ok := Translate(0xffff, false); ok {
		t.Fatal("unknown scan code")
	}
}
func TestFramingAndAddresses(t *testing.T) {
	m := Frame{Motion, -120, -240}
	var buf bytes.Buffer
	m.Write(&buf)
	if r, e := Read(&buf); r != m || e != nil {
		t.Fatal(r, e)
	}
	if _, e := Read(bytes.NewReader([]byte{1, 2})); e != io.ErrUnexpectedEOF {
		t.Fatal(e)
	}
	for _, addr := range []string{"127.0.0.1", "8.8.8.8", "::1", "::", "0.0.0.0", "224.1.2.3", "255.255.255.255", "not an address"} {
		if Local(net.ParseIP(addr)) {
			t.Fatal(addr)
		}
	}
	for _, addr := range []string{"192.168.2.8", "10.2.3.4", "172.20.0.7", "169.254.1.25"} {
		if !Local(net.ParseIP(addr)) {
			t.Fatal(addr)
		}
	}
}
