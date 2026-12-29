package link

import (
	"context"
	"crypto/tls"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiscoveryMetadata(t *testing.T) {
	token := "0123456789ab"
	_, subnet, _ := net.ParseCIDR("192.168.1.10/24")
	a := &net.UDPAddr{IP: net.ParseIP("192.168.1.11"), Port: Port}
	var all []Device
	for _, s := range []byte{Available, Occupied, NeedsAccess} {
		x := response(query+token, "小明的MacBook-Pro.local", s)
		d, ok := parseReply(x, token, a, subnet)
		if !ok || d.Status != s || d.Name != "小明的MacBook-Pro" || d.IP != "192.168.1.11" {
			t.Fatal(d, ok)
		}
		all = append(all, d)
	}
	old, ok := parseReply(response(oldQuery+token, "Mac", Available), token, a, subnet)
	if !ok || old.Status != OldVersion {
		t.Fatal("missing v1 device")
	}
	all = append(all, old, Device{"192.168.1.20", "MacBook", Available})
	out := deviceList(all)
	if len(out) != 2 || out[1].Status != NeedsAccess || out[0].IP != "192.168.1.20" {
		t.Fatal(out)
	}
	for _, bad := range []string{"", reply + token, reply + "0123456789ac" + "x", reply + token + "\x10foo", reply + token + "\x00\xff", oldReply + token + "!"} {
		if _, ok := parseReply(bad, token, a, subnet); ok {
			t.Fatal("accepted invalid reply")
		}
	}
	if response("unrelated request", "name", Available) != "" {
		t.Fatal("unrelated message")
	}
	if strings.ContainsAny(DisplayName("\n bad\u202ename"), "\u202e\n") {
		t.Fatal("name controls")
	}
	a.IP = net.ParseIP("192.168.2.2")
	if _, ok := parseReply(oldReply+token, token, a, subnet); ok {
		t.Fatal("other subnet")
	}
}
func TestDiscoveryLocalUDP(t *testing.T) {
	// Unicast on our own private adapter only. No broadcast or remote host.
	nets := Networks()
	if len(nets) == 0 {
		t.Skip("no local adapter")
	}
	n := nets[0]
	s, e := net.ListenUDP("udp4", &net.UDPAddr{IP: n.IP, Port: Port})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	go func() {
		var b [100]byte
		for {
			l, a, e := s.ReadFromUDP(b[:])
			if e != nil {
				return
			}
			s.WriteToUDP([]byte(response(string(b[:l]), "TestBook", Available)), a)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ch := make(chan Device, 8)
	probe(ctx, n, n.IP, "0123456789ab", ch)
	close(ch)
	var found []Device
	for d := range ch {
		found = append(found, d)
	}
	got := deviceList(found)
	if len(got) != 1 || got[0].Name != "TestBook" || got[0].IP != n.IP.String() {
		t.Fatal(got)
	}
}
func TestLegacyNegotiation(t *testing.T) {
	for _, oldClient := range []bool{false, true} {
		sc, e := ServerTLS()
		if e != nil {
			t.Fatal(e)
		}
		cc := ClientTLS()
		if oldClient {
			cc.NextProtos = []string{Legacy}
		} else {
			sc.NextProtos = []string{Legacy}
		}
		l, r := net.Pipe()
		c, s := tls.Client(l, cc), tls.Server(r, sc)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		ch := make(chan error, 1)
		go func() { ch <- s.HandshakeContext(ctx) }()
		if e = c.HandshakeContext(ctx); e != nil {
			t.Fatal(e)
		}
		if e = <-ch; e != nil || c.ConnectionState().NegotiatedProtocol != Legacy {
			t.Fatal("v1 negotiation", e)
		}
		l.Close()
		r.Close()
		cancel()
	}
}
func TestLayoutEncodingAndRoundTrip(t *testing.T) {
	for _, side := range []int32{Left, Right, Above, Below} {
		for offset := int32(-70); offset <= 70; offset += 5 {
			l := Layout{Side: side, Offset: offset}
			for _, edge := range []bool{true, false} {
				f := l.Entry(edge, 5000)
				d, enabled, ok := decodeEntry(f.X)
				if d != l || edge != enabled || !ok {
					t.Fatal(l, f, d)
				}
			}
			for pos := int32(0); pos <= 10000; pos += 100 {
				v, ok := l.ToMac(pos)
				if !ok {
					continue
				}
				back, valid := l.ToWindows(v)
				if pos != back || !valid {
					t.Fatal(l, pos, back)
				}
			}
		}
	}
	for _, x := range []int32{-2147483648, -1365, -9, 0, 5, 6, 7, 8, 1365, 2147483647} {
		if _, _, ok := decodeEntry(x); ok {
			t.Fatal("invalid entry", x)
		}
	}
}
func TestFourEdgesAndOffsets(t *testing.T) {
	for _, side := range []int32{Left, Right, Above, Below} {
		sink := mock{make(chan Frame, 20)}
		r := Receiver{Sink: sink}
		l := Layout{side, 30}
		_, e := r.Apply(l.Entry(true, 5000))
		if e != nil {
			t.Fatal(e)
		}
		x, y := l.Point(1440, 900, 2000, 24)
		sink.expect(t, Frame{Kind: Enter}, Frame{Motion, x, y})
		motion := Frame{Kind: Motion}
		switch side {
		case Left:
			motion.X = 50
		case Right:
			motion.X = -50
		case Above:
			motion.Y = 50
		case Below:
			motion.Y = -50
		}
		f, e := r.Apply(motion)
		if e != nil || f.Kind != Return || f.Y < 4985 || f.Y > 5015 {
			t.Fatal(side, f, e)
		}
		r.Apply(l.Entry(true, 5000))
		if l.Vertical() {
			r.Apply(Frame{Motion, 2300, 0})
		} else {
			r.Apply(Frame{Motion, 0, 1200})
		}
		f, e = r.Apply(motion)
		if e != nil || f.Kind == Return {
			t.Fatal("crossed a nonoverlapping edge")
		}
		r.Apply(l.Entry(false, 5000))
		if f, _ := r.Apply(motion); f.Kind == Return {
			t.Fatal("hotkey-only bypassed")
		}
	}
}
func TestKeyCatalogAndShortcuts(t *testing.T) {
	for sc := range scanCodes {
		if sources[sc] == "" || targets[scanCodes[sc]] == "" {
			t.Fatal("missing physical key", sc)
		}
	}
	if sources[0x58] != "F12" {
		t.Fatal("F12 must be usable when not bound to switching")
	}
	if sources[0x2e] != "C" || targets[33] != "[" || targets[30] != "]" {
		t.Fatal("incorrect key captions")
	}
	rules := []Rule{{515, 0, 33, Command}, {516, 0, 30, Command}, {0x0f, Option, 48, Command}, {0x3a, 0, 53, 0}, {0x3b, 0, Disabled, 0}, {0x3c, 0, 130, 0}}
	for _, r := range rules {
		if !r.Valid() {
			t.Fatal(r)
		}
	}
	var m Mapper
	var got []Frame
	data := func(k byte, x, y int32) { got = append(got, Frame{k, x, y}) }
	feed := func(keys ...int32) {
		for _, key := range keys {
			m.Input(max(key, -key), key > 0, true, rules, data)
		}
	}
	expect := func(want ...Frame) {
		t.Helper()
		if !slices.Equal(want, got) {
			t.Fatalf("got %v, want %v", got, want)
		}
		got = nil
	}
	feed(515, 516, -515, -516)
	expect(Frame{Key, 55, 1}, Frame{Key, 33, 1}, Frame{Key, 30, 1}, Frame{Key, 33, 0}, Frame{Key, 30, 0}, Frame{Key, 55, 0})
	feed(0x38, 0x0f, -0x0f, -0x38)
	expect(Frame{Key, 58, 1}, Frame{Key, 58, 0}, Frame{Key, 55, 1}, Frame{Key, 48, 1}, Frame{Key, 48, 0}, Frame{Key, 55, 0}, Frame{Key, 58, 1}, Frame{Key, 58, 0})
	feed(0x3a, 0x3a, -0x3a, 0x3b, -0x3b, 0x3c, -0x3c)
	expect(Frame{Key, 53, 1}, Frame{Key, 53, 1}, Frame{Key, 53, 0}, Frame{Button, 2, 1}, Frame{Button, 2, 0})
	feed(0x1d, 515, -515, -0x1d)
	expect(Frame{Key, 55, 1}, Frame{Key, 33, 1}, Frame{Key, 33, 0}, Frame{Key, 55, 0})
	feed(0x58, -0x58, 0xffff, -0xffff)
	expect(Frame{Key, 111, 1}, Frame{Key, 111, 0})
}
func TestRemapReleaseOrder(t *testing.T) {
	rules := []Rule{{0x2e, Control, 21, Command | Shift}}
	var m Mapper
	var got []Frame
	for _, k := range []int32{0x1d, 0x2e, -0x1d, -0x2e} {
		m.Input(max(k, -k), k > 0, true, rules, func(kind byte, x, y int32) { got = append(got, Frame{kind, x, y}) })
	}
	want := []Frame{{Key, 55, 1}, {Key, 56, 1}, {Key, 21, 1}, {Key, 21, 0}, {Key, 55, 0}, {Key, 56, 0}}
	if !slices.Equal(want, got) {
		t.Fatal(got)
	}
	for _, r := range []Rule{{0xffff, 0, 0, 0}, {0x2e, 0, Disabled, Command}, {0x3b, 0, 55, Command}, {0x2e, 0, 199, 0}, {0x1d, Control, 59, 0}} {
		if r.Valid() {
			t.Fatal("invalid mapping accepted", r)
		}
	}
}

// Exercise the whole v2 wire path, including mapping a mouse side button,
// holding it across an edge, and returning only after the shortcut is up.
func TestV2PairedOffsetAndMappedButton(t *testing.T) {
	c, s := pair(t, true)
	if c.ConnectionState().NegotiatedProtocol != Protocol {
		t.Fatal("expected v2")
	}
	sink := mock{make(chan Frame, 24)}
	done := make(chan error, 1)
	go func() { done <- Receive(s, sink) }()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	write := func(f Frame) {
		t.Helper()
		if err := f.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	layout := Layout{Side: Above, Offset: 25}
	write(layout.Entry(true, 7500))
	var mapper Mapper
	rules := []Rule{{From: MouseSource + 3, To: 33, With: Command}}
	click := func(down bool) {
		mapper.Input(MouseSource+3, down, true, rules, func(k byte, x, y int32) { write(Frame{k, x, y}) })
	}
	click(true)
	write(Frame{Motion, 0, 60})
	click(false)
	write(Frame{Motion, 0, 12})
	sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 719, 875}, Frame{Key, 55, 1}, Frame{Key, 33, 1},
		Frame{Motion, 719, 899}, Frame{Key, 33, 0}, Frame{Key, 55, 0}, Frame{Kind: Leave})
	if f, err := Read(c); err != nil || f.Kind != Return || f.Y < 7490 || f.Y > 7510 {
		t.Fatalf("offset return: %+v, %v", f, err)
	}
	c.NetConn().Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("receiver still running after disconnect")
	}
}
