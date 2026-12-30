// Package updater checks the public LinkDesk release feed. Peer connections
// cannot select an update, a repository, an executable, or a download URL.
package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const Version = "2.4.0"
const repository = "tuotian6666-gif/LinkDesk"
const feed = "https://api.github.com/repos/" + repository + "/releases/latest"
const latestPage = "https://github.com/" + repository + "/releases/latest"
const tagPrefix = "https://github.com/" + repository + "/releases/tag/"
const base = "https://github.com/" + repository + "/releases/download/"
const maxDownload = 64 << 20
const windowsAsset = "LinkDesk.exe"
const macAsset = "LinkDesk-Mac.zip"

var (
	errNetwork   = errors.New("无法连接 GitHub，请检查网络后重试。")
	errRateLimit = errors.New("GitHub 暂时限制访问，请稍后重试。")
	errMetadata  = errors.New("发布信息不完整或格式不正确，请稍后重试。")
	errVerify    = errors.New("更新包校验失败，已取消安装。")
)

type asset struct {
	Name, State, Digest string
	Size                int64
	URL                 string `json:"browser_download_url"`
}

type release struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Body              string
	Assets            []asset
}

type candidate struct {
	tag, notes string
	file       asset
}

// Accept canonical numeric stable tags only, even if a prerelease was
// accidentally marked as latest. Never offer an equal or older version.
func version(tag string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	if !strings.HasPrefix(tag, "v") || len(parts) != 3 {
		return v, false
	}
	for i, s := range parts {
		n, err := strconv.ParseUint(s, 10, 31)
		if err != nil || strconv.FormatUint(n, 10) != s {
			return v, false
		}
		v[i] = int(n)
	}
	return v, true
}

func selectRelease(r release, platform string) (*candidate, error) {
	if r.Draft || r.Prerelease {
		return nil, nil
	}
	next, ok := version(r.Tag)
	if !ok {
		return nil, errMetadata
	}
	current, ok := version("v" + Version)
	if !ok {
		return nil, errMetadata
	}
	for i, n := range next {
		if n > current[i] {
			break
		}
		if n < current[i] || i == 2 {
			return nil, nil
		}
	}
	name := map[string]string{"windows": windowsAsset, "darwin": macAsset}[platform]
	if name == "" {
		return nil, errMetadata
	}
	var match *candidate
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		h, err := hex.DecodeString(strings.TrimPrefix(a.Digest, "sha256:"))
		if match != nil || a.State != "uploaded" || a.Size <= 0 || a.Size > maxDownload ||
			a.URL != base+r.Tag+"/"+name || !strings.HasPrefix(a.Digest, "sha256:") ||
			err != nil || len(h) != sha256.Size {
			return nil, errMetadata
		}
		match = &candidate{r.Tag, summary(r.Body), a}
	}
	if match == nil {
		return nil, errMetadata
	}
	return match, nil
}

func summary(body string) string {
	s, _, _ := strings.Cut(body, "### SHA-256")
	s = strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n') || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(strings.TrimLeft(line, "# "), "**", ""))
		if line != "" {
			lines = append(lines, line)
		}
		if len(lines) >= 5 {
			break
		}
	}
	r := []rune(strings.Join(lines, "\n"))
	if len(r) > 280 {
		return string(r[:280]) + "…"
	}
	return string(r)
}

func allowRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 3 || via[0].URL.String() == feed ||
		req.URL.Scheme != "https" || req.URL.User != nil {
		return errMetadata
	}
	switch req.URL.Host {
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
		return nil
	}
	return errMetadata
}

func request(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errMetadata
	}
	req.Header.Set("User-Agent", "LinkDesk/"+Version)
	if url == feed {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errNetwork
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return nil, errRateLimit
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errNetwork
	}
	if resp.ContentLength > maxBytes {
		return nil, errVerify
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, errNetwork
	}
	if int64(len(b)) > maxBytes {
		return nil, errVerify
	}
	return b, nil
}

func fallbackCheckLatestPage(ctx context.Context, baseClient *http.Client) (*candidate, error) {
	noRedir := &http.Client{
		Transport: baseClient.Transport,
		Timeout:   baseClient.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestPage, nil)
	if err != nil {
		return nil, errRateLimit
	}
	req.Header.Set("User-Agent", "LinkDesk/"+Version)
	resp, err := noRedir.Do(req)
	if err != nil {
		return nil, errRateLimit
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusTemporaryRedirect {
		return nil, errRateLimit
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, tagPrefix) {
		return nil, errRateLimit
	}
	tag := strings.TrimPrefix(loc, tagPrefix)
	next, ok := version(tag)
	if !ok {
		return nil, errRateLimit
	}
	current, ok := version("v" + Version)
	if !ok {
		return nil, errRateLimit
	}
	for i, n := range next {
		if n > current[i] {
			return nil, fmt.Errorf("发现新版 %s，但 GitHub API 暂时限流，请稍后重试或前往 Releases 页面下载。", tag)
		}
		if n < current[i] || i == 2 {
			return nil, nil
		}
	}
	return nil, nil
}

func check(ctx context.Context, client *http.Client, platform string) (*candidate, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, err := request(ctx, client, feed, 1<<20)
	if err != nil {
		if errors.Is(err, errRateLimit) {
			return fallbackCheckLatestPage(ctx, client)
		}
		return nil, err
	}
	var r release
	if json.Unmarshal(data, &r) != nil {
		return nil, errMetadata
	}
	return selectRelease(r, platform)
}

func (c *candidate) download(ctx context.Context, client *http.Client) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	data, err := request(ctx, client, c.file.URL, c.file.Size)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	want, _ := hex.DecodeString(strings.TrimPrefix(c.file.Digest, "sha256:"))
	if int64(len(data)) != c.file.Size || !bytes.Equal(hash[:], want) {
		return nil, errVerify
	}
	return data, nil
}

func (c *candidate) question() string {
	return fmt.Sprintf("邻键 %s  →  %s   ·   %.1f MiB\n\n%s\n\n从 GitHub 下载并校验，保留旧版备份后重启邻键。两台电脑需分别更新。", Version, strings.TrimPrefix(c.tag, "v"), float64(c.file.Size)/(1<<20), c.notes)
}

var client = &http.Client{CheckRedirect: allowRedirect}

func latest(ctx context.Context) (*candidate, error) {
	return check(ctx, client, runtime.GOOS)
}
