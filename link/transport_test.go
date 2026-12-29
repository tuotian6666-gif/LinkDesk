package link

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"
)

func TestTailAddressPolicy(t *testing.T) {
	for _, s := range []string{"100.64.0.1", "100.127.255.254", "100.67.12.9", "100.115.94.2", "100.100.1.8"} {
		ip := net.ParseIP(s)
		if !TailIP(ip) || Local(ip) {
			t.Fatal("incorrect tunnel or broadcast classification", s)
		}
	}
	for _, s := range []string{"", "100.63.255.255", "100.128.0.0", "100.100.100.100", "100.100.0.1", "100.115.92.2", "100.115.93.254", "10.20.0.2", "8.8.8.8", "127.0.0.1", "::1", "fd7a:115c:a1e0::1"} {
		if TailIP(net.ParseIP(s)) {
			t.Fatal("accepted unsupported address", s)
		}
	}
	a, b, c := net.ParseIP("100.84.1.2"), net.ParseIP("100.84.1.3"), net.ParseIP("192.168.1.5")
	if !AcceptPeer(a, b, []net.IP{a}) || !AcceptPeer(c, net.ParseIP("192.168.1.8"), nil) {
		t.Fatal("valid connection rejected")
	}
	for _, tc := range []struct {
		local, peer net.IP
		tunnels     []net.IP
	}{{a, b, nil}, {a, b, []net.IP{b}}, {c, b, []net.IP{a}}, {a, c, []net.IP{a}}, {a, a, []net.IP{a}}, {a, net.ParseIP("8.8.8.8"), []net.IP{a}}} {
		if AcceptPeer(tc.local, tc.peer, tc.tunnels) {
			t.Fatal("cross-interface connection")
		}
	}
	if !tailInterface("Tailscale", net.FlagUp) || !tailInterface("utun4", net.FlagUp|net.FlagPointToPoint) || tailInterface("Wi-Fi", net.FlagUp) || tailInterface("Tailscale", 0) || tailInterface("utun2", net.FlagUp|net.FlagLoopback) {
		t.Fatal("tunnel selection")
	}
}

// Simulate backpressure during a handoff. No socket reads are possible until
// after the drag and key burst has accumulated. Every discrete event must
// survive, and repeated delta packets must not replay as a long sequence.
func TestStalledHandoffAndDrag(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	s.SetDeadline(time.Now().Add(3 * time.Second))
	in := make(chan Frame, 1024)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go Send(ctx, c, in, func(int32) {})
	in <- Frame{Enter, 1, 5000}
	time.Sleep(15 * time.Millisecond)
	for range 202 {
		in <- Frame{Motion, 2, 1}
	}
	in <- Frame{Button, 0, 1}
	for range 345 {
		in <- Frame{Motion, -1, 1}
	}
	in <- Frame{Button, 0, 0}
	in <- Frame{Scroll, 0, 120}
	in <- Frame{Key, 8, 1}
	in <- Frame{Key, 8, 0}
	in <- Frame{Leave, 0, 0}
	time.Sleep(65 * time.Millisecond)
	var got []Frame
	var dx, dy int32
	count := 0
	for {
		f, err := Read(s)
		if err != nil {
			t.Fatal(err)
		}
		if f.Kind == Ping {
			continue
		}
		if f.Kind == Motion {
			dx += f.X
			dy += f.Y
			count++
			continue
		}
		if dx != 0 || dy != 0 {
			got = append(got, Frame{Motion, dx, dy})
			dx, dy = 0, 0
		}
		got = append(got, f)
		if f.Kind == Leave {
			break
		}
	}
	want := []Frame{{Enter, 1, 5000}, {Motion, 404, 202}, {Button, 0, 1}, {Motion, -345, 345}, {Button, 0, 0}, {Scroll, 0, 120}, {Key, 8, 1}, {Key, 8, 0}, {Leave, 0, 0}}
	if !slices.Equal(got, want) || count > 5 {
		t.Fatalf("%d motion frames, %v", count, got)
	}
	t.Logf("547 queued moves became %d motion frames with exact drag and click positions", count)
}
func TestFirstMotionAndReentry(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	s.SetDeadline(time.Now().Add(3 * time.Second))
	in := make(chan Frame, 5)
	go Send(t.Context(), c, in, func(int32) {})
	for range 8 {
		for _, f := range []Frame{{Enter, -3, 3200}, {Motion, 2, -1}, {Leave, 0, 0}} {
			in <- f
			got, e := Read(s)
			if e != nil || got != f {
				t.Fatal("handoff order", got, e)
			}
		}
	}
}
func TestPairedHeartbeatLatency(t *testing.T) {
	c, s := pair(t, true)
	in := make(chan Frame, 8)
	rtt := make(chan time.Duration, 8)
	go SendWithLatency(t.Context(), c, in, func(int32) {}, func(d time.Duration) { rtt <- d })
	s.SetDeadline(time.Now().Add(2 * time.Second))
	in <- Frame{Kind: Ping}
	f, e := Read(s)
	if e != nil || f.Kind != Ping {
		t.Fatal(f, e)
	}
	time.Sleep(15 * time.Millisecond)
	if e = (Frame{Kind: Pong}).Write(s); e != nil {
		t.Fatal(e)
	}
	select {
	case got := <-rtt:
		if got < 10*time.Millisecond || got > time.Second {
			t.Fatal("invalid RTT", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no RTT sample")
	}
}
func TestPairedWarmupBeforeEntry(t *testing.T) {
	c, s := pair(t, true)
	defer c.NetConn().Close()
	defer s.NetConn().Close()
	sink := mock{make(chan Frame, 8)}
	go Receive(s, sink)
	in := make(chan Frame, 5)
	go Send(t.Context(), c, in, func(int32) {})
	in <- Frame{Kind: Ping}
	in <- Frame{Enter, 1, 5000}
	in <- Frame{Motion, 12, 7}
	in <- Frame{Button, 0, 1}
	in <- Frame{Leave, 0, 0}
	sink.expect(t, Frame{Kind: Enter}, Frame{Motion, 24, 449}, Frame{Motion, 36, 456}, Frame{Button, 0, 1}, Frame{Button, 0, 0}, Frame{Kind: Leave})
}
