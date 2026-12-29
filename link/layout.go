package link

// Offsets are expressed as a percentage of the common, normalized screen
// dimension. Positive means the Mac is lower (horizontal) or farther right.
type Layout struct {
	Side   int32
	Offset int32
}

const (
	Right int32 = 1
	Left  int32 = -1
	Above int32 = -3
	Below int32 = 3
)

func (l Layout) Valid() bool {
	return (l.Side == Right || l.Side == Left || l.Side == Above || l.Side == Below) && l.Offset >= -70 && l.Offset <= 70
}
func (l Layout) Vertical() bool { return l.Side == Above || l.Side == Below }
func (l Layout) Legacy() bool   { return !l.Vertical() && l.Offset == 0 }
func (l Layout) Name() string {
	switch l.Side {
	case Right:
		return "右"
	case Left:
		return "左"
	case Above:
		return "上"
	case Below:
		return "下"
	}
	return ""
}
func (l Layout) ToMac(win int32) (int32, bool) {
	v := win - l.Offset*100
	return max(0, min(10000, v)), v >= 0 && v <= 10000
}
func (l Layout) ToWindows(mac int32) (int32, bool) {
	return (Layout{Offset: -l.Offset}).ToMac(mac)
}

// Legacy Enter codes ±1/±2 remain valid. New directions use ±3/±4.
// The high portion carries a signed percentage biased by 100 when needed.
func (l Layout) Entry(edge bool, win int32) Frame {
	side := l.Side
	if side < 0 {
		side = -side
	}
	if !edge {
		side++
	}
	if l.Offset != 0 {
		side += 8 * (l.Offset + 100)
	}
	if l.Side < 0 {
		side = -side
	}
	v, _ := l.ToMac(win)
	return Frame{Enter, side, v}
}
func decodeEntry(x int32) (Layout, bool, bool) {
	if x == 0 || x < -1364 || x > 1364 {
		return Layout{}, false, false
	}
	n := max(x, -x)
	side := n % 8
	if side < 1 || side > 4 {
		return Layout{}, false, false
	}
	edge := side%2 != 0
	if !edge {
		side--
	}
	if x < 0 {
		side = -side
	}
	l := Layout{Side: side}
	if n >= 8 {
		l.Offset = n/8 - 100
	}
	return l, edge, l.Valid()
}
func (l Layout) Point(w, h, ratio, inset int32) (int32, int32) {
	if l.Vertical() {
		y := inset
		if l.Side == Above {
			y = h - 1 - inset
		}
		return (w - 1) * ratio / 10000, y
	}
	x := inset
	if l.Side == Left {
		x = w - 1 - inset
	}
	return x, (h - 1) * ratio / 10000
}
func (l Layout) Along(w, h, x, y int32) int32 {
	pos, span := y, h-1
	if l.Vertical() {
		pos, span = x, w-1
	}
	if span < 1 {
		return 0
	}
	return (max(0, min(span, pos))*10000 + span/2) / span
}
