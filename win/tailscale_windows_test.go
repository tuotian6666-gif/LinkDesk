package main

import (
	"linkdesk/link"
	"strings"
	"testing"
	"time"
)

func TestTailStatusFiltering(t *testing.T) {
	data := `{"BackendState":"Running","Self":{"TailscaleIPs":["100.66.10.3"]},"Peer":{
 "mac":{"OS":"macOS","Online":true,"HostName":"Book.local","TailscaleIPs":["100.66.10.4","fd7a:115c:a1e0::8"]},
 "mac2":{"OS":"Darwin","Online":true,"DNSName":"Air.example.ts.net.","TailscaleIPs":["100.66.10.5"]},
 "off":{"OS":"macOS","Online":false,"TailscaleIPs":["100.66.10.6"]},
 "other":{"OS":"Windows","Online":true,"TailscaleIPs":["100.66.10.7"]},
 "bad":{"OS":"macOS","Online":true,"TailscaleIPs":["100.66.10.3","8.8.8.8","100.100.100.100"]}}}`
	got := tailDevices([]byte(data))
	if len(got) != 2 || got[0].Name != "Air" || got[1].Name != "Book" || got[1].Status != link.TailOnline || !strings.Contains(got[1].Label(), "Tailscale") {
		t.Fatal(got)
	}
	if len(tailDevices([]byte(strings.Replace(data, "Running", "Stopped", 1)))) != 0 || len(tailDevices([]byte("{"))) != 0 {
		t.Fatal("offline or invalid status")
	}
}
func TestQuickSwitchTiming(t *testing.T) {
	c := capture{settings: defaults()}
	if !c.Quick || c.edgeDelay() != 65*time.Millisecond {
		t.Fatal("quick mode")
	}
	c.Quick = false
	if c.edgeDelay() != 220*time.Millisecond {
		t.Fatal("compatibility mode")
	}
}
