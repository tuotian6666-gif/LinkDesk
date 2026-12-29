package link

import (
	"context"
	"crypto/rand"
	"net"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	query    = "LinkDesk-2-find-"
	reply    = "LinkDesk-2-here-"
	oldQuery = "LinkDesk-1-find-"
	oldReply = "LinkDesk-1-here-"
)
const (
	Available byte = iota
	NeedsAccess
	Occupied
	OldVersion
	TailOnline
)

type Device struct {
	IP, Name string
	Status   byte
}

func (d Device) Label() string {
	desc := "可连接"
	switch d.Status {
	case NeedsAccess:
		desc = "待授权"
	case Occupied:
		desc = "使用中"
	case TailOnline:
		return "Tailscale   ·   " + d.Name + "   ·   " + d.IP + "   ·   在线"
	case OldVersion:
		desc = "旧版"
	}
	return d.Name + "   ·   " + d.IP + "   ·   " + desc
}
func DisplayName(s string) string {
	var r []rune
	for _, ch := range strings.TrimSuffix(s, ".local") {
		if unicode.IsLetter(ch) || unicode.IsNumber(ch) || strings.ContainsRune(" -_.'’", ch) {
			r = append(r, ch)
		}
		if len(r) >= 24 {
			break
		}
	}
	if name := strings.TrimSpace(string(r)); name != "" {
		return name
	}
	return "Mac"
}
func response(request, name string, status byte) string {
	if len(request) != len(query)+12 {
		return ""
	}
	token := request[len(query):]
	switch request[:len(query)] {
	case query:
		return reply + token + string([]byte{status}) + DisplayName(name)
	case oldQuery:
		return oldReply + token
	}
	return ""
}
func parseReply(raw, token string, a *net.UDPAddr, n *net.IPNet) (Device, bool) {
	if a.Port != Port || !Local(a.IP) || !n.Contains(a.IP) || len(token) != 12 {
		return Device{}, false
	}
	d := Device{IP: a.IP.String(), Name: "Mac", Status: OldVersion}
	if raw == oldReply+token {
		return d, true
	}
	if !strings.HasPrefix(raw, reply+token) {
		return Device{}, false
	}
	info := raw[len(reply)+len(token):]
	if len(info) < 2 || len(info) > 97 || info[0] < Available || info[0] > Occupied || !utf8.ValidString(info[1:]) {
		return Device{}, false
	}
	d.Status = info[0]
	d.Name = DisplayName(info[1:])
	return d, true
}
func Advertise(ctx context.Context, name string, status func() byte) {
	s, err := net.ListenUDP("udp4", &net.UDPAddr{Port: Port})
	if err != nil {
		return
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	var buf [128]byte
	for {
		n, a, e := s.ReadFromUDP(buf[:])
		if e != nil {
			return
		}
		if !Local(a.IP) {
			continue
		}
		out := response(string(buf[:n]), name, status())
		if out != "" {
			s.WriteToUDP([]byte(out), a)
		}
	}
}
func probe(ctx context.Context, n *net.IPNet, b net.IP, token string, ch chan<- Device) {
	s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: n.IP})
	if err != nil {
		return
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	var buf [192]byte
	for _, prefix := range []string{query, oldQuery, query} {
		s.SetDeadline(time.Now().Add(330 * time.Millisecond))
		_, err := s.WriteToUDP([]byte(prefix+token), &net.UDPAddr{IP: b, Port: Port})
		if err != nil {
			return
		}
		for {
			l, a, err := s.ReadFromUDP(buf[:])
			if err != nil {
				break
			}
			if d, ok := parseReply(string(buf[:l]), token, a, n); ok {
				ch <- d
			}
		}
	}
}
func deviceList(found []Device) []Device {
	seen := map[string]Device{}
	for _, d := range found {
		if prev, ok := seen[d.IP]; !ok || prev.Status == OldVersion || d.Status != OldVersion {
			seen[d.IP] = d
		}
	}
	list := make([]Device, 0, len(seen))
	for _, d := range seen {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Status != b.Status {
			return a.Status < b.Status
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.IP < b.IP
	})
	return list
}

// Only a LinkDesk response with this round's nonce qualifies. Discovery
// results are suggestions and never grant permission to send input.
func Discover(ctx context.Context) []Device {
	token := make([]byte, 12)
	rand.Read(token)
	ch := make(chan Device)
	pending := 0
	for _, n := range Networks() {
		ones, bits := n.Mask.Size()
		if bits != 32 || ones >= 31 {
			continue
		}
		b := make(net.IP, 4)
		for i := range b {
			b[i] = n.IP[i] | ^n.Mask[i]
		}
		if !Local(b) {
			continue
		}
		pending++
		go func() { probe(ctx, n, b, string(token), ch); ch <- Device{} }()
	}
	var found []Device
	for pending > 0 {
		d := <-ch
		if d.IP == "" {
			pending--
		} else if len(found) < 256 {
			found = append(found, d)
		}
	}
	return deviceList(found)
}
