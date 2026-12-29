package link

import (
	"fmt"
	"sort"
	"strings"
)

const (
	Control uint8 = 1 << iota
	Option
	Shift
	Command
)
const (
	Disabled    int32 = -1
	MouseSource int32 = 512
	MouseTarget int32 = 128
)

type Rule struct {
	From int32
	Mods uint8
	To   int32
	With uint8
}
type Choice struct {
	ID   int32
	Name string
}

var SourceKeys, TargetKeys []Choice
var sources = map[int32]string{}
var targets = map[int32]string{}

func init() {
	for offset, group := range map[int32]string{
		1:     "Esc 1 2 3 4 5 6 7 8 9 0 - = Backspace Tab",
		0x10:  "Q W E R T Y U I O P [ ] Enter 左Ctrl A S",
		0x20:  "D F G H J K L ; ' ` 左Shift \\ Z X C V",
		0x30:  "B N M , . / 右Shift 数字键盘* 左Alt 空格 CapsLock F1 F2 F3 F4 F5",
		0x40:  "F6 F7 F8 F9 F10 NumLock",
		0x47:  "数字键盘7 数字键盘8 数字键盘9 数字键盘- 数字键盘4 数字键盘5 数字键盘6 数字键盘+ 数字键盘1 数字键盘2 数字键盘3 数字键盘0 数字键盘.",
		0x56:  "ISO键 F11 F12",
		0x11c: "数字键盘Enter 右Ctrl",
		0x135: "数字键盘/",
		0x138: "右Alt",
		0x147: "Home 上方向键 PageUp",
		0x14b: "左方向键", 0x14d: "右方向键",
		0x14f: "End 下方向键 PageDown Insert Delete",
		0x15b: "左Win 右Win",
	} {
		for i, name := range strings.Fields(group) {
			sc := offset + int32(i)
			sources[sc] = name
			targets[scanCodes[sc]] = name
		}
	}
	for k, name := range map[int32]string{59: "左Control", 62: "右Control", 58: "左Option", 61: "右Option", 55: "左Command", 54: "右Command", 36: "Return", 51: "Delete 退格", 117: "向前删除", 71: "Clear", 114: "Help", 111: "F12", 105: "F13", 107: "F14", 113: "F15", Disabled: "禁用此键"} {
		targets[k] = name
	}
	for i, s := range []string{"鼠标中键", "鼠标侧键 1", "鼠标侧键 2"} {
		sources[MouseSource+2+int32(i)] = s
		targets[MouseTarget+2+int32(i)] = s
	}
	for k, n := range sources {
		SourceKeys = append(SourceKeys, Choice{k, n})
	}
	for k, n := range targets {
		TargetKeys = append(TargetKeys, Choice{k, n})
	}
	for _, keys := range [][]Choice{SourceKeys, TargetKeys} {
		sort.Slice(keys, func(i, j int) bool {
			a, b := keys[i].Name, keys[j].Name
			if strings.HasPrefix(a, "鼠标") != strings.HasPrefix(b, "鼠标") {
				return strings.HasPrefix(a, "鼠标")
			}
			return a < b
		})
	}
}

// SourceModifier returns the same mask for the left and right physical keys.
func SourceModifier(sc int32) uint8 {
	switch sc {
	case 0x1d, 0x11d:
		return Control
	case 0x38, 0x138:
		return Option
	case 0x2a, 0x36:
		return Shift
	case 0x15b, 0x15c:
		return Command
	}
	return 0
}
func modTarget(k int32) uint8 {
	switch k {
	case 59, 62:
		return Control
	case 58, 61:
		return Option
	case 56, 60:
		return Shift
	case 54, 55:
		return Command
	}
	return 0
}
func (r Rule) Valid() bool {
	return !Reserved(r.From, r.Mods) && sources[r.From] != "" && targets[r.To] != "" && r.Mods < 16 && r.With < 16 &&
		(r.Mods == 0 || SourceModifier(r.From) == 0) && r.With&modTarget(r.To) == 0 && (r.To != Disabled || r.With == 0)
}
func (r Rule) SameSource(other Rule) bool { return r.From == other.From && r.Mods == other.Mods }
func SourceName(sc int32, mods uint8) string {
	if sources[sc] == "" {
		return ""
	}
	return chord(mods, sources[sc], false)
}
func chord(mods uint8, s string, mac bool) string {
	names := []string{"Ctrl", "Alt", "Shift", "Win"}
	if mac {
		names = []string{"Control", "Option", "Shift", "Command"}
	}
	out := ""
	for i, n := range names {
		if mods&(1<<i) != 0 {
			out += n + " + "
		}
	}
	return out + s
}
func (r Rule) String() string {
	return fmt.Sprintf("%s    →    %s", chord(r.Mods, sources[r.From], false), chord(r.With, targets[r.To], true))
}
func Bind(rules []Rule, from int32, mods uint8, swap bool) Rule {
	var simple Rule
	for _, r := range rules {
		if r.From != from {
			continue
		}
		if mods == r.Mods {
			return r
		}
		if r.Mods == 0 {
			simple = r
		}
	}
	if simple.From != 0 {
		return simple
	}
	if from >= MouseSource {
		return Rule{From: from, To: MouseTarget + from - MouseSource}
	}
	k, ok := Translate(from, swap)
	if !ok {
		k = Disabled
	}
	return Rule{From: from, To: k}
}

// Freeze the selected rule until its physical key is up. Rebuild the union
// of held targets so overlapping shortcuts cannot release each other's keys.
type Mapper struct {
	held []Rule
	sent [133]bool
}

func (m *Mapper) Reset() { m.held = m.held[:0]; m.sent = [133]bool{} }
func emitKey(emit func(byte, int32, int32), key int32, down bool) {
	var state int32
	if down {
		state = 1
	}
	if key >= MouseTarget {
		emit(Button, key-MouseTarget, state)
	} else {
		emit(Key, key, state)
	}
}
func (m *Mapper) Input(sc int32, down, swap bool, rules []Rule, emit func(byte, int32, int32)) {
	if _, ok := sources[sc]; !ok {
		return
	}
	found := -1
	var mods uint8
	for i, v := range m.held {
		if v.From == sc {
			found = i
		}
		mods |= SourceModifier(v.From)
	}
	if down {
		if found >= 0 {
			key := m.held[found].To
			if key >= 0 && key < MouseTarget && modTarget(key) == 0 && m.sent[key] {
				emitKey(emit, key, true)
			}
			return
		}
		m.held = append(m.held, Bind(rules, sc, mods, swap))
	} else if found >= 0 {
		m.held = append(m.held[:found], m.held[found+1:]...)
	} else {
		return
	}
	var consumed uint8
	for _, r := range m.held {
		consumed |= r.Mods
	}
	var want [133]bool
	for _, r := range m.held {
		if SourceModifier(r.From)&consumed != 0 || r.To < 0 || r.To >= int32(len(want)) {
			continue
		}
		for i, k := range [...]int32{59, 58, 56, 55} {
			if r.With&(1<<i) != 0 {
				want[k] = true
			}
		}
		want[r.To] = true
	}
	for _, press := range []bool{false, true} {
		for _, modifier := range []bool{press, !press} {
			for i, on := range want {
				if on == press && on != m.sent[i] && (modTarget(int32(i)) != 0) == modifier {
					emitKey(emit, int32(i), on)
					m.sent[i] = on
				}
			}
		}
	}
}
