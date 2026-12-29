package link

import (
	"context"
	"net"
	"time"
)

// Send never runs on the OS input thread. Missing replies, a blocked writer
// or cancellation terminates the session, even if one direction still works.
func Send(ctx context.Context, c net.Conn, in <-chan Frame, back func(int32)) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		defer stop()
		for {
			c.SetReadDeadline(time.Now().Add(Timeout))
			f, err := Read(c)
			if err != nil {
				return
			}
			switch f.Kind {
			case Pong:
			case Return:
				if f.Y < 0 || f.Y > 10000 {
					return
				}
				back(f.Y)
			default:
				return
			}
		}
	}()
	ping := time.NewTicker(400 * time.Millisecond)
	defer ping.Stop()
	// Bound packet rate on high-polling mice. Flush movement before clicks,
	// wheel or key events, retaining the original order.
	var move Frame
	var flush <-chan time.Time
	write := func(f Frame) bool {
		c.SetWriteDeadline(time.Now().Add(time.Second))
		return f.Write(c) == nil
	}
	for {
		var f Frame
		select {
		case <-ctx.Done():
			return
		case <-flush:
			if !write(move) {
				return
			}
			move, flush = Frame{}, nil
			continue
		case <-ping.C:
			f = Frame{Kind: Ping}
		case frame, ok := <-in:
			if !ok {
				return
			}
			f = frame
		}
		if ctx.Err() != nil {
			return
		}
		if f.Kind == Motion {
			if flush == nil {
				flush = time.After(2 * time.Millisecond)
			}
			move.Kind = Motion
			move.X += f.X
			move.Y += f.Y
			if move.X > -8000 && move.X < 8000 && move.Y > -8000 && move.Y < 8000 {
				continue
			}
			f = move
			move, flush = Frame{}, nil
		}
		if flush != nil {
			if !write(move) {
				return
			}
			move, flush = Frame{}, nil
		}
		if !write(f) {
			return
		}
	}
}
