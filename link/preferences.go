package link

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"time"
)

func Emergency(scan int32, mods uint8) bool {
	return scan == 0x58 && mods == Control|Option|Shift
}
func Reserved(scan int32, mods uint8) bool {
	return Emergency(scan, mods) || scan == 0x1f && mods == Command|Shift
}

type Shortcut struct {
	Enabled bool
	Scan    int32
	Mods    uint8
}

func (k Shortcut) Valid() bool {
	extended := k.Scan >= 0x64 && k.Scan <= 0x6e || k.Scan == 0x76
	return k.Mods < 16 && !Reserved(k.Scan, k.Mods) && SourceModifier(k.Scan) == 0 &&
		(extended || sources[k.Scan] != "")
}

// This is the complete allowlist. Never serialize a platform configuration,
// custom rules, device addresses, clipboard state or file permissions here.
type Preferences struct {
	Layout
	Edge, Quick, Reverse, Swap, Shake, Auto bool
	Hot                                     Shortcut
}

func (p Preferences) Valid() bool { return p.Layout.Valid() && p.Hot.Valid() }

const (
	preferenceSnapshot byte = 26
	preferenceEdit     byte = 27
	displaySize        byte = 28
	preferenceSize          = 7
)

const (
	Saved byte = iota
	SessionOnly
	Conflict
)

type PreferenceUpdate struct {
	Preferences
	Revision int32
	Result   byte
}

var errPreferences = errors.New("invalid preference message")

// Windows owns the revision. A Mac edit cites the snapshot it was based on.
// A fresh stream and revision are allocated only after each successful pair.
type PreferenceSync struct {
	ctx     context.Context
	mac     bool
	in, out chan PreferenceUpdate
	size    atomic.Pointer[Display]
}
type Display struct{ Width, Height int32 }

func (s *PreferenceSync) Display() Display {
	if s != nil {
		if d := s.size.Load(); d != nil {
			return *d
		}
	}
	return Display{}
}
func (s *PreferenceSync) setDisplay(h Frame) bool {
	if s == nil || s.mac || h.X < 64 || h.Y < 64 || h.X > 100000 || h.Y > 100000 {
		return false
	}
	s.size.Store(&Display{h.X, h.Y})
	return true
}

func NewPreferenceSync(ctx context.Context, protocol string, mac bool) *PreferenceSync {
	if protocol != Protocol {
		return nil
	}
	return &PreferenceSync{ctx: ctx, mac: mac, in: make(chan PreferenceUpdate, 8), out: make(chan PreferenceUpdate, 8)}
}
func (s *PreferenceSync) Poll() (PreferenceUpdate, bool) {
	if s != nil && s.ctx.Err() == nil {
		select {
		case p := <-s.in:
			return p, true
		default:
		}
	}
	return PreferenceUpdate{}, false
}
func (s *PreferenceSync) Send(p PreferenceUpdate) bool {
	if s == nil || s.ctx.Err() != nil || !p.Valid() || p.Revision <= 0 || p.Result > Conflict || s.mac && p.Result != Saved {
		return false
	}
	select {
	case s.out <- p:
		return true
	default:
		return false
	}
}
func (s *PreferenceSync) Run(conn net.Conn, stop context.CancelFunc) {
	kind := preferenceSnapshot
	if s.mac {
		kind = preferenceEdit
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case p := <-s.out:
			if s.ctx.Err() != nil {
				return
			}
			h := (Frame{kind, p.Revision, preferenceSize}).Bytes()
			var data [9 + preferenceSize]byte
			copy(data[:], h[:])
			data[9], data[10] = byte(p.Side), byte(p.Offset)
			for i, flag := range [...]bool{p.Edge, p.Quick, p.Reverse, p.Swap, p.Shake, p.Auto, p.Hot.Enabled} {
				if flag {
					data[11] |= 1 << i
				}
			}
			binary.BigEndian.PutUint16(data[12:14], uint16(p.Hot.Scan))
			data[14], data[15] = p.Hot.Mods, p.Result
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			if n, err := conn.Write(data[:]); err != nil || n != len(data) {
				stop()
				return
			}
		}
	}
}
func (s *PreferenceSync) handle(h Frame, r io.Reader) error {
	if s == nil || h.X <= 0 || h.Y != preferenceSize || s.mac && h.Kind != preferenceSnapshot || !s.mac && h.Kind != preferenceEdit {
		return errPreferences
	}
	var b [preferenceSize]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return err
	}
	flags := b[2]
	p := PreferenceUpdate{Revision: h.X, Result: b[6], Preferences: Preferences{
		Layout: Layout{int32(int8(b[0])), int32(int8(b[1]))},
		Edge:   flags&1 != 0, Quick: flags&2 != 0, Reverse: flags&4 != 0, Swap: flags&8 != 0,
		Shake: flags&16 != 0, Auto: flags&32 != 0,
		Hot: Shortcut{flags&64 != 0, int32(binary.BigEndian.Uint16(b[3:5])), b[5]},
	}}
	if !p.Valid() || flags&128 != 0 || p.Result > Conflict || !s.mac && p.Result != Saved {
		return errPreferences
	}
	select {
	case s.in <- p:
		return nil
	default:
		return errPreferences
	}
}
