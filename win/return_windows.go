package main

import (
	"linkdesk/link"
	"sync/atomic"
	"time"
)

type peerHeartbeat struct{ last atomic.Pointer[time.Time] }

func (p *peerHeartbeat) mark() {
	now := time.Now()
	p.last.Store(&now)
}
func (c *capture) checkPeer(now time.Time) bool {
	if !c.remote || c.heartbeat == nil {
		return true
	}
	last := c.entered
	if t := c.heartbeat.last.Load(); t != nil && t.After(last) {
		last = *t
	}
	if now.Sub(last) <= 3500*time.Millisecond {
		return true
	}
	c.timedOut = true
	c.abort()
	return false
}

// Independently integrate physical movement using the paired Mac's screen
// size. Windows can return before any reply, even with a stalled network.
type returnGuard struct {
	link.Display
	x, y, pressure int32
	first, last    time.Time
}

func (g *returnGuard) start(d link.Display, l link.Layout, ratio int32) {
	*g = returnGuard{Display: d}
	if d.Width != 0 {
		g.x, g.y = l.Point(d.Width, d.Height, ratio, 24)
	}
}
func (g *returnGuard) move(l link.Layout, dx, dy int32, held bool, now time.Time) (int32, bool) {
	if g.Width == 0 {
		return 0, false
	}
	x, y := g.x+dx, g.y+dy
	g.x, g.y = max(0, min(x, g.Width-1)), max(0, min(y, g.Height-1))
	var over int32
	switch l.Side {
	case link.Right:
		over = -x
	case link.Left:
		over = x - g.Width + 1
	case link.Above:
		over = y - g.Height + 1
	case link.Below:
		over = -y
	}
	if over < 0 || now.Sub(g.last) > 180*time.Millisecond {
		g.pressure = 0
		g.first = time.Time{}
	}
	if over <= 0 {
		return 0, false
	}
	if g.first.IsZero() {
		g.first = now
	}
	g.last = now
	g.pressure += over
	ratio, overlap := l.ToWindows(l.Along(g.Width, g.Height, g.x, g.y))
	if !held && overlap && g.pressure >= 8 {
		return ratio, true
	}
	// A deliberate sustained push also works outside the shared segment
	// or with a missed key/button release. Short drags stay on the Mac.
	return ratio, g.pressure >= 80 && now.Sub(g.first) >= 500*time.Millisecond
}
func (c *capture) motion(dx, dy int32, now time.Time) {
	if !c.checkPeer(now) {
		return
	}
	if c.Edge && !c.exporting {
		held := c.keys != [256]bool{} || c.buttons != [5]bool{}
		if ratio, ok := c.guard.move(c.Layout, dx, dy, held, now); ok {
			c.leave(ratio)
			return
		}
	}
	c.send(link.Motion, dx, dy)
}
