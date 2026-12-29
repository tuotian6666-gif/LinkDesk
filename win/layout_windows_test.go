package main

import (
	"linkdesk/link"
	"os"
	"path/filepath"
	"testing"
)

func TestDragPositions(t *testing.T) {
	for _, d := range []int32{link.Left, link.Right, link.Above, link.Below} {
		for o := int32(-70); o <= 70; o += 5 {
			l := link.Layout{Side: d, Offset: o}
			if got := snap(center(l)); got != l {
				t.Fatal(l, got)
			}
		}
	}
}
func TestOffsetEdgesOnSecondaryDisplay(t *testing.T) {
	m := rect{-1920, -440, 0, 640}
	for _, tc := range []struct {
		side    int32
		p, out  point
		overlap bool
	}{
		{link.Left, point{-1920, -300}, point{-1921, -300}, false},
		{link.Right, point{-1, 400}, point{0, 400}, true},
		{link.Above, point{-1200, -440}, point{-1200, -441}, true},
		{link.Below, point{-1820, 639}, point{-1820, 640}, false},
	} {
		a, b, ok := edgeInfo(link.Layout{Side: tc.side, Offset: 30}, tc.p, m)
		if a != 0 || b != tc.out || ok != tc.overlap {
			t.Fatal(tc, a, b, ok)
		}
	}
}
func TestSettingsValidationAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs", "settings.json")
	s := defaults()
	s.Rules = []link.Rule{{From: 0x1e, To: 0}}
	if e := writeConfig(path, s); e != nil {
		t.Fatal(e)
	}
	s2, e := readConfig(path)
	if e != nil || !s2.Auto || s2.Rules[0].To != 0 {
		t.Fatal(e)
	}
	s.Rules = append(s.Rules, s.Rules[0])
	if e := writeConfig(path, s); e != nil {
		t.Fatal(e)
	}
	if _, e := readConfig(path); e == nil {
		t.Fatal("duplicate rules accepted")
	}
	os.WriteFile(path, []byte(`{"Side":3,"Offset":-500}`), 0600)
	if _, e := readConfig(path); e == nil {
		t.Fatal("invalid layout accepted")
	}
}

func TestReturnToFacingWindowsEdge(t *testing.T) {
	// A secondary display with both coordinates negative. A 25% offset
	// makes the midpoint on the Mac correspond to 75% on Windows.
	c := capture{m: rect{-1920, -1080, 0, 0}, from: point{-500, -300}}
	for _, tc := range []struct {
		side int32
		want point
	}{
		{link.Left, point{-1892, -271}},
		{link.Right, point{-29, -271}},
		{link.Above, point{-481, -1052}},
		{link.Below, point{-481, -29}},
	} {
		c.Layout = link.Layout{Side: tc.side, Offset: 25}
		ratio, ok := c.ToWindows(5000)
		if got := c.returnPoint(ratio); !ok || got != tc.want {
			t.Fatalf("side %d returned to %v, want %v", tc.side, got, tc.want)
		}
		if got := c.returnPoint(-1); got != c.from {
			t.Fatalf("F12 failed to restore the original point: %v", got)
		}
	}
}
