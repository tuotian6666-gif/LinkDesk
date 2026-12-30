package link

import (
	"context"
	"net"
	"time"
)

func Send(ctx context.Context, c net.Conn, in <-chan Frame, back func(int32)) {
	SendWithLatency(ctx, c, in, back, nil)
}

// Run on a worker, never on the input thread. Heartbeats contain no input.
// All supported versions echo one Pong per Ping in the same ordered stream.
func SendWithLatency(ctx context.Context, c net.Conn, in <-chan Frame, back func(int32), sample func(time.Duration)) {
	SendSession(ctx, c, in, back, sample, nil)
}
func SendSession(ctx context.Context, c net.Conn, in <-chan Frame, back func(int32), sample func(time.Duration), board *Clipboard) {
	SendDesktop(ctx, c, in, back, sample, board, nil, nil)
}
func SendDesktop(ctx context.Context, c net.Conn, in <-chan Frame, back func(int32), sample func(time.Duration), board *Clipboard, files *Files, prefs *PreferenceSync) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	pending := make(chan time.Time, 64)
	go func() {
		defer stop()
		for {
			c.SetReadDeadline(time.Now().Add(Timeout))
			f, err := Read(c)
			if err != nil {
				return
			}
			switch f.Kind {
			case displaySize:
				if !prefs.setDisplay(f) {
					return
				}
			case preferenceEdit:
				if prefs.handle(f, c) != nil {
					return
				}
			case DragReturn:
				if files.Signal(f) != nil {
					return
				}
			case fileOffer, edgeOffer, fileAccept, fileBlock, fileAck, fileSeal, fileSaved, fileStop:
				if files.handle(f, c) != nil {
					return
				}
			case clipOffer, clipText:
				if board.handle(f, c) != nil {
					return
				}
			case Pong:
				select {
				case sent := <-pending:
					if sample != nil {
						sample(time.Since(sent))
					}
				default:
					return
				}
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
	ping := time.NewTicker(200 * time.Millisecond)
	defer ping.Stop()
	// Send the first move immediately. Pace only consecutive motion, retaining
	// every delta and flushing before each button, scroll or key transition.
	var burstUntil time.Time
	timer := time.NewTimer(2 * time.Millisecond)
	timer.Stop()
	defer timer.Stop()
	var wake <-chan time.Time
	var last time.Time
	var move Frame
	var buf [18]byte
	write := func(f Frame) bool {
		if wake != nil {
			timer.Stop()
			wake = nil
		}
		n := 0
		if move.Kind == Motion {
			b := move.Bytes()
			copy(buf[:], b[:])
			n = 9
			move = Frame{}
			last = time.Now()
		}
		if f.Kind != 0 {
			if f.Kind == Enter || f.Kind == Leave {
				last = time.Time{}
				if f.Kind == Enter {
					burstUntil = time.Now().Add(handoffWindow)
					files.prioritizeInput()
				}
			}
			if f.Kind == Ping {
				select {
				case pending <- time.Now():
				default:
					return false
				}
			}
			b := f.Bytes()
			copy(buf[n:], b[:])
			n += 9
		}
		if n == 0 {
			return true
		}
		c.SetWriteDeadline(time.Now().Add(3 * time.Second))
		sent, err := c.Write(buf[:n])
		return err == nil && sent == n
	}
	for {
		var f Frame
		select {
		case <-ctx.Done():
			return
		case <-wake:
			wake = nil
			if !write(Frame{}) {
				return
			}
			continue
		case <-ping.C:
			f = Frame{Kind: Ping}
		case frame, ok := <-in:
			if !ok {
				write(Frame{})
				return
			}
			f = frame
			if f.Kind == Ping {
				files.prioritizeInput()
			}
		}
		if ctx.Err() != nil {
			return
		}
		if f.Kind != Motion {
			if !write(f) {
				return
			}
			continue
		}
		// A slow write can leave a burst of motion in the queue. Drain consecutive
		// samples with a bounded loop, never moving one across a discrete event.
		for i := 0; ; i++ {
			if f.Kind != Motion {
				if !write(f) {
					return
				}
				break
			}
			if f.X < -32768 || f.X > 32768 || f.Y < -32768 || f.Y > 32768 {
				return
			}
			x, y := move.X+f.X, move.Y+f.Y
			if x < -32768 || x > 32768 || y < -32768 || y > 32768 {
				if !write(Frame{}) {
					return
				}
				x, y = f.X, f.Y
			}
			move = Frame{Motion, x, y}
			if i < 1023 && len(in) > 0 {
				f = <-in
				continue
			}
			interval := time.Millisecond
			if !time.Now().Before(burstUntil) {
				interval = 1200 * time.Microsecond
			}
			remaining := interval - time.Since(last)
			if remaining <= 0 {
				if !write(Frame{}) {
					return
				}
			} else if wake == nil {
				timer.Reset(remaining)
				wake = timer.C
			}
			break
		}
	}
}
