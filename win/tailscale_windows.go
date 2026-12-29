package main

import (
	"context"
	"encoding/json"
	"linkdesk/link"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Only read the status of the installed client. We never enumerate a subnet,
// dial peers to discover them or write tailnet metadata to disk.
type tailPeer struct {
	HostName, DNSName, OS string
	Online                bool
	TailscaleIPs          []string
}
type tailStatus struct {
	BackendState string
	Self         tailPeer
	Peer         map[string]tailPeer
}

func tailDevices(data []byte) []link.Device {
	var s tailStatus
	if json.Unmarshal(data, &s) != nil || s.BackendState != "Running" {
		return nil
	}
	own := make(map[string]bool)
	for _, addr := range s.Self.TailscaleIPs {
		own[addr] = true
	}
	var out []link.Device
	seen := map[string]bool{}
	for _, p := range s.Peer {
		if !p.Online || (!strings.EqualFold(p.OS, "macOS") && !strings.EqualFold(p.OS, "darwin")) {
			continue
		}
		for _, addr := range p.TailscaleIPs {
			ip := net.ParseIP(addr)
			if !link.TailIP(ip) || own[ip.String()] || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			name := p.HostName
			if name == "" {
				name, _, _ = strings.Cut(p.DNSName, ".")
			}
			out = append(out, link.Device{IP: ip.String(), Name: link.DisplayName(name), Status: link.TailOnline})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].IP < out[j].IP
		}
		return out[i].Name < out[j].Name
	})
	return out
}
func onlineMacs(ctx context.Context) []link.Device {
	base := os.Getenv("ProgramFiles")
	if !filepath.IsAbs(base) {
		return nil
	}
	exe := filepath.Join(base, "Tailscale", "tailscale.exe")
	if _, err := os.Stat(exe); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "status", "--json")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return tailDevices(out)
}
func findDevices(ctx context.Context) []link.Device {
	peers := make(chan []link.Device, 1)
	go func() { peers <- onlineMacs(ctx) }()
	local := link.Discover(ctx)
	return append(local, (<-peers)...)
}
