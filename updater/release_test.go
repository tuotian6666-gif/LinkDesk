package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func example(tag string) release {
	r := release{Tag: tag, Body: "## 新版\n\n**改进响应**\n### SHA-256\n仅在网页显示"}
	for _, name := range []string{macAsset, windowsAsset} {
		r.Assets = append(r.Assets, asset{Name: name, State: "uploaded", Size: 4, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("data"))), URL: base + tag + "/" + name})
	}
	return r
}

func TestStableVersions(t *testing.T) {
	for _, tag := range []string{"v0.9.0", "v1.99.0", "v" + Version} {
		if c, e := selectRelease(example(tag), "windows"); e != nil || c != nil {
			t.Fatal(tag)
		}
	}
	for _, tag := range []string{"v2.10.0", "v3.0.0", "v120.0.1"} {
		for platform, name := range map[string]string{"windows": windowsAsset, "darwin": macAsset} {
			c, e := selectRelease(example(tag), platform)
			if e != nil || c == nil || c.file.Name != name || c.notes != "新版\n改进响应" {
				t.Fatal(c, e)
			}
		}
	}
	for _, tag := range []string{"v3.2.1-beta", "v3.0", "v3.00.1", "v3.0.0/other", "3.0.1", "v.3.0.1", "v999999999999.0.1"} {
		if c, e := selectRelease(example(tag), "windows"); e == nil || c != nil {
			t.Fatal(tag)
		}
	}
	for _, flag := range []bool{true, false} {
		r := example("v3.4.5")
		r.Draft, r.Prerelease = flag, !flag
		if c, e := selectRelease(r, "windows"); e != nil || c != nil {
			t.Fatal(r)
		}
	}
}

func TestRequireExactAsset(t *testing.T) {
	for i, change := range []func(*release){
		func(r *release) { r.Assets = r.Assets[:1] },
		func(r *release) { r.Assets = append(r.Assets, r.Assets[1]) },
		func(r *release) { r.Assets[1].Digest = "" },
		func(r *release) { r.Assets[1].Digest = "sha256:123" },
		func(r *release) { r.Assets[1].Size = maxDownload + 1 },
		func(r *release) { r.Assets[1].Size = 0 },
		func(r *release) { r.Assets[1].State = "new" },
		func(r *release) { r.Assets[1].URL = "https://example.org/LinkDesk.exe" },
		func(r *release) { r.Assets[1].URL = base + "v1.0.0/" + windowsAsset },
	} {
		r := example("v5.0.0")
		change(&r)
		if c, e := selectRelease(r, "windows"); c != nil || e == nil {
			t.Fatal(i)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(data string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data)), ContentLength: -1, Header: make(http.Header)}
}
func TestCheckAndDownload(t *testing.T) {
	data := "data"
	r := example("v3.5.7")
	cl := &http.Client{CheckRedirect: allowRedirect, Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected headers")
		}
		switch req.URL.String() {
		case feed:
			return response(fmt.Sprintf(`{"tag_name":"%s","assets":[{"name":"%s","state":"uploaded","size":4,"digest":"%s","browser_download_url":"%s"}]}`, r.Tag, windowsAsset, r.Assets[1].Digest, r.Assets[1].URL)), nil
		case r.Assets[1].URL:
			resp := response("")
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://release-assets.githubusercontent.com/test")
			return resp, nil
		case "https://release-assets.githubusercontent.com/test":
			return response(data), nil
		default:
			t.Fatal("unexpected URL")
			return nil, errNetwork
		}
	})}
	c, e := check(t.Context(), cl, "windows")
	if e != nil || c == nil {
		t.Fatal(e)
	}
	if b, e := c.download(t.Context(), cl); e != nil || string(b) != "data" {
		t.Fatal(e)
	}
	for _, data = range []string{"date", "da", "data2"} {
		if b, e := c.download(t.Context(), cl); e != errVerify || b != nil {
			t.Fatal("invalid download", e)
		}
	}
}
func TestRateLimitFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		location string
		wantErr  string
	}{
		{"same-version", "https://github.com/" + repository + "/releases/tag/v" + Version, ""},
		{"older-version", "https://github.com/" + repository + "/releases/tag/v2.0.0", ""},
		{"newer-version", "https://github.com/" + repository + "/releases/tag/v9.0.0", "v9.0.0"},
		{"bad-location", "https://example.org/evil", "暂时限制"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cl := &http.Client{CheckRedirect: allowRedirect, Transport: transport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.String() {
				case feed:
					resp := response("rate limited")
					resp.StatusCode = http.StatusForbidden
					return resp, nil
				case latestPage:
					resp := response("")
					resp.StatusCode = http.StatusFound
					resp.Header.Set("Location", tc.location)
					return resp, nil
				default:
					t.Fatal("unexpected URL:", req.URL.String())
					return nil, errNetwork
				}
			})}
			c, err := check(t.Context(), cl, "windows")
			if c != nil {
				t.Fatalf("fallback should never return unverified candidate: %+v", c)
			}
			if tc.wantErr == "" && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestRejectRedirect(t *testing.T) {
	from, _ := http.NewRequest("GET", base+"v3.0.0/LinkDesk.exe", nil)
	api, _ := http.NewRequest("GET", feed, nil)
	for _, url := range []string{"http://release-assets.githubusercontent.com/file", "https://objects.githubusercontent.com.example.org/file", "https://example.org/file", "https://objects.githubusercontent.com:456/file"} {
		to, _ := http.NewRequest("GET", url, nil)
		if allowRedirect(to, []*http.Request{from}) == nil {
			t.Fatal(url)
		}
	}
	to, _ := http.NewRequest("GET", "https://objects.githubusercontent.com/file", nil)
	if allowRedirect(to, []*http.Request{api}) == nil {
		t.Fatal("redirected metadata")
	}
}

func TestScheduleAndConsent(t *testing.T) {
	old := client
	defer func() { client = old }()
	var calls int
	client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != feed {
			return nil, errNetwork
		}
		body, _ := json.Marshal(example("v3.5.1"))
		return response(string(body)), nil
	})}
	ui := make(chan func(), 3)
	var reserved, asked bool
	u := Controller{
		Dispatch: func(f func()) { ui <- f }, Active: func() bool { return false },
		Reserve: func() bool {
			if reserved {
				return false
			}
			reserved = true
			return true
		},
		Release: func() { reserved = false }, Refresh: func() {},
		Confirm: func(s string) bool { asked = true; return false },
	}
	u.Tick(t.Context())
	u.Tick(t.Context())
	select {
	case f := <-ui:
		f()
	case <-time.After(3 * time.Second):
		t.Fatal("check timeout")
	}
	if u.Caption() != "发现新版" || asked || calls != 1 || time.Until(u.next) < 23*time.Hour {
		t.Fatal("background notification")
	}
	reserved = true
	u.Check(t.Context(), true)
	if asked {
		t.Fatal("prompted during session")
	}
	reserved = false
	u.Check(t.Context(), true)
	if !asked || reserved || u.Busy() || !u.Available() || calls != 1 {
		t.Fatal("decline should preserve offer without installing")
	}
}

func TestCheckFailures(t *testing.T) {
	for _, bad := range []string{"bad", "limit", "large", "network"} {
		cl := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			resp := response("{")
			switch bad {
			case "limit":
				resp.StatusCode = 429
			case "large":
				resp.ContentLength = 1<<20 + 1
			case "network":
				return nil, context.DeadlineExceeded
			}
			return resp, nil
		})}
		if c, e := check(t.Context(), cl, "windows"); e == nil || c != nil {
			t.Fatal(bad)
		}
	}
}

func TestReplacementAndRollback(t *testing.T) {
	for _, mode := range []string{"ok", "missing", "cannot start", "existing backup"} {
		root := t.TempDir()
		target, fresh, backup := filepath.Join(root, "邻键.exe"), filepath.Join(root, "fresh"), filepath.Join(root, "backup")
		for p, data := range map[string]string{target: "old", fresh: "new"} {
			if err := os.WriteFile(p, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if mode == "missing" {
			os.Remove(fresh)
		}
		if mode == "existing backup" {
			os.WriteFile(backup, []byte("keep"), 0600)
		}
		err := replace(target, fresh, backup, func(p string) error {
			if mode == "cannot start" {
				return errors.New("failure")
			}
			return nil
		})
		got, _ := os.ReadFile(target)
		saved, _ := os.ReadFile(backup)
		if mode == "ok" {
			if err != nil || string(got) != "new" || string(saved) != "old" {
				t.Fatal(err)
			}
		} else if err == nil || string(got) != "old" || (mode == "existing backup" && string(saved) != "keep") {
			t.Fatal(mode, err)
		}
	}
}

func TestMacArchiveLayout(t *testing.T) {
	for _, mode := range []string{"ok", "parent", "duplicate", "symlink", "unknown"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for i, n := range []string{"Info.plist", "MacOS/LinkDesk", "Resources/linkdesk.icns", "Resources/NOTICE.txt", "_CodeSignature/CodeResources"} {
			h := &zip.FileHeader{Name: "LinkDesk.app/Contents/" + n}
			if i == 1 {
				switch mode {
				case "parent":
					h.Name = "LinkDesk.app/Contents/../unwanted"
				case "duplicate":
					h.Name = "LinkDesk.app/Contents/Info.plist"
				case "symlink":
					h.SetMode(os.ModeSymlink | 0777)
				case "unknown":
					h.Name = "LinkDesk.app/Contents/extra"
				}
			}
			w, e := z.CreateHeader(h)
			if e != nil {
				t.Fatal(e)
			}
			w.Write([]byte("sample"))
		}
		if e := z.Close(); e != nil {
			t.Fatal(e)
		}
		_, err := unpackMac(b.Bytes(), t.TempDir())
		if (mode == "ok") != (err == nil) {
			t.Fatal(mode, err)
		}
	}
	if validWindows([]byte("not an executable"), "v5.1.0") {
		t.Fatal("invalid PE")
	}
}
