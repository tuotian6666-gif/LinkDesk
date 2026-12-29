package link

import (
	"net"
	"strings"
)

// TailIP classifies device addresses. RFC 6598 is shared with other networks,
// so it is never sufficient to grant access or to use a LAN interface.
func TailIP(ip net.IP) bool {
	v := ip.To4()
	if v == nil || v[0] != 100 || v[1] < 64 || v[1] > 127 {
		return false
	}
	if v[1] == 100 && (v[2] == 0 || v[2] == 100) {
		return false
	}
	return v[1] != 115 || (v[2] != 92 && v[2] != 93)
}

func tailInterface(name string, flags net.Flags) bool {
	if flags&net.FlagUp == 0 || flags&net.FlagLoopback != 0 {
		return false
	}
	name = strings.ToLower(name)
	return name == "tailscale" || strings.HasPrefix(name, "tailscale ") || strings.HasPrefix(name, "tailscale0") || (strings.HasPrefix(name, "utun") && flags&net.FlagPointToPoint != 0)
}

func TailAddresses() []net.IP {
	var out []net.IP
	list, _ := net.Interfaces()
	for _, nic := range list {
		if !tailInterface(nic.Name, nic.Flags) {
			continue
		}
		addrs, _ := nic.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && TailIP(n.IP) {
				out = append(out, n.IP.To4())
			}
		}
	}
	return out
}

// Accept a tailnet connection only when it actually terminates on the
// tunnel's own IP. LAN discovery stays confined to local broadcast networks.
func AcceptPeer(local, peer net.IP, tunnels []net.IP) bool {
	if Local(local) {
		return Local(peer)
	}
	if !TailIP(peer) || !TailIP(local) || local.Equal(peer) {
		return false
	}
	for _, ip := range tunnels {
		if ip.Equal(local) {
			return true
		}
	}
	return false
}
