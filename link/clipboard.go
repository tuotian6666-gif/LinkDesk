package link

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Protocols 3 and above, after both sides have completed Pair. All application
// messages are written atomically as one TLS Write, including the header.
const MaxClipboard = 64 * 1024
const (
	clipOffer byte = 13
	clipText  byte = 14
)

var errClip = errors.New("invalid clipboard message")

type Board interface {
	Sequence() uint64
	ReadText() (string, bool)
	WriteText(string) bool
}

// State belongs to this connection only. The network reader never accesses
// the system clipboard. The UI thread samples it only after mutual opt-in.
type Clipboard struct {
	mu                 sync.Mutex
	ctx                context.Context
	wake               chan struct{}
	local, peer, epoch int32
	announce, baseline bool
	last               uint64
	incoming, outgoing string
	clock, revision    uint64
	side               uint64
}

func NewClipboard(ctx context.Context, mac bool) *Clipboard {
	b := &Clipboard{ctx: ctx, wake: make(chan struct{}, 1)}
	if mac {
		b.side = 1
	}
	return b
}
func (b *Clipboard) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}
func (b *Clipboard) clear() {
	b.incoming = ""
	b.outgoing = ""
	b.baseline = false
}
func (b *Clipboard) Toggle() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil {
		return
	}
	b.clear()
	if b.local != 0 {
		b.local = 0
	} else {
		b.epoch++
		b.local = b.epoch
	}
	b.announce = true
	b.signal()
}
func (b *Clipboard) State() (on, ready bool) {
	if b == nil {
		return false, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	on = b.local != 0 && b.ctx.Err() == nil
	return on, on && b.peer != 0
}
func validText(s string) bool {
	return len(s) > 0 && len(s) <= MaxClipboard && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Poll on the thread that owns the native pasteboard. Its initial sequence
// is a watermark: turning on sharing never transmits previous clipboard data.
func (b *Clipboard) Poll(board Board) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.ctx.Err() != nil || b.local == 0 || b.peer == 0 {
		b.mu.Unlock()
		return
	}
	local, peer := b.local, b.peer
	baseline, last := b.baseline, b.last
	b.mu.Unlock()
	seq := board.Sequence()
	var text string
	if baseline && seq != last {
		var ok bool
		text, ok = board.ReadText()
		if !ok || board.Sequence() != seq {
			return
		}
	}
	b.mu.Lock()
	if b.ctx.Err() != nil || local != b.local || peer != b.peer {
		b.mu.Unlock()
		return
	}
	b.baseline = true
	b.last = seq
	if baseline && seq != last {
		b.incoming = ""
		b.outgoing = ""
		if validText(text) {
			b.clock++
			b.revision = b.clock<<1 | b.side
			b.outgoing = text
			b.signal()
		}
	}
	data := b.incoming
	b.mu.Unlock()
	if data == "" || b.ctx.Err() != nil || board.Sequence() != seq {
		return
	}
	if !board.WriteText(data) {
		return
	}
	after := board.Sequence()
	b.mu.Lock()
	defer b.mu.Unlock()
	if local == b.local && peer == b.peer {
		b.last = after
		if b.incoming == data {
			b.incoming = ""
		}
	}
}

func (b *Clipboard) next() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil {
		return nil
	}
	if b.announce {
		b.announce = false
		h := (Frame{Kind: clipOffer, X: b.local}).Bytes()
		return h[:]
	}
	if b.outgoing == "" || b.local == 0 || b.peer == 0 {
		return nil
	}
	h := (Frame{clipText, int32(len(b.outgoing)), b.peer}).Bytes()
	packet := make([]byte, 17+len(b.outgoing))
	copy(packet, h[:])
	binary.BigEndian.PutUint64(packet[9:], b.revision)
	copy(packet[17:], b.outgoing)
	b.outgoing = ""
	return packet
}
func (b *Clipboard) Run(conn net.Conn, stop context.CancelFunc) {
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-b.wake:
		}
		for {
			p := b.next()
			if p == nil {
				break
			}
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			if n, err := conn.Write(p); err != nil || n != len(p) {
				stop()
				return
			}
		}
	}
}
func (b *Clipboard) handle(f Frame, r io.Reader) error {
	if b == nil {
		return errClip
	}
	if f.Kind == clipOffer {
		if f.X < 0 || f.Y != 0 {
			return errClip
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.peer != f.X {
			b.clear()
			b.peer = f.X
		}
		return nil
	}
	if f.Kind != clipText || f.X <= 0 || f.X > MaxClipboard || f.Y <= 0 {
		return errClip
	}
	payload := make([]byte, 8+int(f.X))
	if _, err := io.ReadFull(r, payload); err != nil {
		return err
	}
	rev := binary.BigEndian.Uint64(payload)
	s := string(payload[8:])
	if !validText(s) || rev < 2 || rev>>62 != 0 || rev&1 == b.side {
		return errClip
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// The receiver's offer number rejects delayed data from a previous enable.
	// A logical sequence and a fixed tie break converge on simultaneous copies.
	if b.ctx.Err() == nil && b.local == f.Y && b.peer != 0 && rev > b.revision {
		b.clock = rev >> 1
		b.revision = rev
		b.incoming = s
		b.outgoing = ""
	}
	return nil
}
