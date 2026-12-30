package link

import (
	"errors"
	"net"
	"time"
)

// Scan is a Windows set-1 code with E0 represented by bit 8.
var scanCodes = map[int32]int32{
	0x01: 53, 0x02: 18, 0x03: 19, 0x04: 20, 0x05: 21, 0x06: 23, 0x07: 22, 0x08: 26,
	0x09: 28, 0x0a: 25, 0x0b: 29, 0x0c: 27, 0x0d: 24, 0x0e: 51, 0x0f: 48,
	0x10: 12, 0x11: 13, 0x12: 14, 0x13: 15, 0x14: 17, 0x15: 16, 0x16: 32, 0x17: 34,
	0x18: 31, 0x19: 35, 0x1a: 33, 0x1b: 30, 0x1c: 36, 0x1d: 59, 0x1e: 0, 0x1f: 1,
	0x20: 2, 0x21: 3, 0x22: 5, 0x23: 4, 0x24: 38, 0x25: 40, 0x26: 37, 0x27: 41,
	0x28: 39, 0x29: 50, 0x2a: 56, 0x2b: 42, 0x2c: 6, 0x2d: 7, 0x2e: 8, 0x2f: 9,
	0x30: 11, 0x31: 45, 0x32: 46, 0x33: 43, 0x34: 47, 0x35: 44, 0x36: 60, 0x37: 67,
	0x38: 58, 0x39: 49, 0x3a: 57, 0x3b: 122, 0x3c: 120, 0x3d: 99, 0x3e: 118, 0x3f: 96,
	0x40: 97, 0x41: 98, 0x42: 100, 0x43: 101, 0x44: 109, 0x45: 71, 0x47: 89, 0x48: 91,
	0x49: 92, 0x4a: 78, 0x4b: 86, 0x4c: 87, 0x4d: 88, 0x4e: 69, 0x4f: 83, 0x50: 84,
	0x51: 85, 0x52: 82, 0x53: 65, 0x56: 10, 0x57: 103, 0x58: 111,
	0x11c: 76, 0x11d: 62, 0x135: 75, 0x138: 61, 0x147: 115, 0x148: 126, 0x149: 116,
	0x14b: 123, 0x14d: 124, 0x14f: 119, 0x150: 125, 0x151: 121, 0x152: 114,
	0x153: 117, 0x15b: 55, 0x15c: 54,
}

func Translate(scan int32, swapCtrl bool) (int32, bool) {
	v, ok := scanCodes[scan]
	if swapCtrl {
		switch v {
		case 59:
			v = 55
		case 62:
			v = 54
		case 55:
			v = 59
		case 54:
			v = 62
		}
	}
	return v, ok
}

type Sink interface {
	Size() (int32, int32)
	Move(x, y, dx, dy int32)
	Click(button int32, down bool)
	Wheel(horizontal, vertical int32)
	Type(key int32, down, repeat bool)
	Active(bool)
}
type Receiver struct {
	Sink
	width, height, x, y, pressure int32
	layout                        Layout
	edge                          bool
	active                        bool
	keys                          [128]bool
	buttons                       [5]bool
}

func (r *Receiver) Release() {
	if !r.active {
		return
	}
	for i, held := range r.buttons {
		if held {
			r.Click(int32(i), false)
			r.buttons[i] = false
		}
	}
	for i, held := range r.keys {
		if held {
			r.Type(int32(i), false, false)
			r.keys[i] = false
		}
	}
	r.active = false
	r.Active(false)
}
func (r *Receiver) Apply(f Frame) (Frame, error) {
	bad := errors.New("invalid input")
	switch f.Kind {
	case Ping:
		return Frame{Kind: Pong}, nil
	case Leave:
		r.Release()
	case Enter:
		layout, edge, ok := decodeEntry(f.X)
		if !ok || f.Y < 0 || f.Y > 10000 {
			return Frame{}, bad
		}
		r.Release()
		r.width, r.height = r.Size()
		if r.width < 64 || r.height < 64 || r.width > 100000 || r.height > 100000 {
			return Frame{}, bad
		}
		r.layout, r.edge = layout, edge
		r.x, r.y = layout.Point(r.width, r.height, f.Y, 24)
		r.pressure = 0
		r.active = true
		r.Active(true)
		r.Move(r.x, r.y, 0, 0)
	case Motion, Button, Key, Scroll:
		if !r.active {
			return Frame{}, nil
		} // already in flight during an edge return
		switch f.Kind {
		case Motion:
			if f.X < -32768 || f.X > 32768 || f.Y < -32768 || f.Y > 32768 {
				return Frame{}, bad
			}
			x, y := r.x+f.X, r.y+f.Y
			var over int32
			switch r.layout.Side {
			case Right:
				over = -x
			case Left:
				over = x - r.width + 1
			case Above:
				over = y - r.height + 1
			case Below:
				over = -y
			}
			win, overlap := r.layout.ToWindows(r.layout.Along(r.width, r.height, x, y))
			if !r.edge || !overlap || over < 0 || r.buttons != [5]bool{} || r.keys != [128]bool{} {
				r.pressure = 0
			} else {
				r.pressure += over
			}
			if r.pressure >= 8 {
				r.Release()
				return Frame{Kind: Return, Y: win}, nil
			}
			x = max(0, min(x, r.width-1))
			y = max(0, min(y, r.height-1))
			r.Move(x, y, x-r.x, y-r.y)
			r.x, r.y = x, y
		case Button:
			if f.X < 0 || f.X >= 5 || f.Y < 0 || f.Y > 1 {
				return Frame{}, bad
			}
			if r.buttons[f.X] != (f.Y == 1) {
				r.buttons[f.X] = f.Y == 1
				r.Click(f.X, f.Y == 1)
			}
		case Key:
			if f.X < 0 || f.X >= 128 || f.Y < 0 || f.Y > 1 {
				return Frame{}, bad
			}
			if f.Y == 1 || r.keys[f.X] {
				r.Type(f.X, f.Y == 1, f.Y == 1 && r.keys[f.X])
				r.keys[f.X] = f.Y == 1
			}
		case Scroll:
			if f.X < -32768 || f.X > 32768 || f.Y < -32768 || f.Y > 32768 {
				return Frame{}, bad
			}
			r.Wheel(f.X, f.Y)
		}
	default:
		return Frame{}, bad
	}
	return Frame{}, nil
}

const Timeout = 8000 * time.Millisecond

func Receive(conn net.Conn, s Sink) error {
	return ReceiveSession(conn, s, nil)
}
func ReceiveSession(conn net.Conn, s Sink, board *Clipboard) error {
	return ReceiveDesktop(conn, s, board, nil, nil)
}
func ReceiveDesktop(conn net.Conn, s Sink, board *Clipboard, files *Files, prefs *PreferenceSync) error {
	r := Receiver{Sink: s}
	defer r.Release()
	var sent Display
	announce := func(w, h int32) error {
		sent = Display{w, h}
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		return (Frame{displaySize, w, h}).Write(conn)
	}
	if prefs != nil {
		if err := announce(s.Size()); err != nil {
			return err
		}
	}
	for {
		conn.SetReadDeadline(time.Now().Add(Timeout))
		in, err := Read(conn)
		if err != nil {
			return err
		}
		if in.Kind == preferenceSnapshot {
			if err := prefs.handle(in, conn); err != nil {
				return err
			}
			continue
		}
		if in.Kind == DragBegin || in.Kind == DragEnd {
			if in.Kind == DragBegin && !r.active {
				return errPacket
			}
			if err := files.Signal(in); err != nil {
				return err
			}
			if in.Kind == DragBegin {
				r.edge = false
			} else if in.X == 0 && r.active {
				r.edge = true
			}
			continue
		}
		if in.Kind >= fileOffer && in.Kind <= fileStop || in.Kind == edgeOffer {
			if err := files.handle(in, conn); err != nil {
				return err
			}
			continue
		}
		if in.Kind == clipOffer || in.Kind == clipText {
			if err := board.handle(in, conn); err != nil {
				return err
			}
			continue
		}
		out, err := r.Apply(in)
		if err != nil {
			return err
		}
		if prefs != nil && in.Kind == Enter && (sent.Width != r.width || sent.Height != r.height) {
			if err := announce(r.width, r.height); err != nil {
				return err
			}
		}
		if files != nil {
			if in.Kind == Enter {
				files.prioritizeInput()
			}
			if in.Kind == Enter && r.edge {
				l := r.layout
				files.Layout.Store(&l)
			}
			if !r.active {
				files.Layout.Store(nil)
			}
		}
		if out.Kind != 0 {
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			if err = out.Write(conn); err != nil {
				return err
			}
		}
	}
}
