package link

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxFiles = 16
const MaxBatch int64 = 16 << 30
const fileBlockSize = 16 << 10

var errNames = errors.New("请使用普通文件名，避免重名、隐藏文件或不兼容的字符")
var errFiles = errors.New("每批可拖入 1–16 个普通文件，合计不超过 16 GiB")
var errLocal = errors.New("无法读取文件，或源文件已发生变化")
var errStore = errors.New("未能保存，请检查下载文件夹权限和可用空间")

type FileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func FileSize(n int64) string {
	for i, unit := range []string{"GiB", "MiB", "KiB"} {
		base := int64(1) << (30 - 10*i)
		if n >= base {
			return fmt.Sprintf("%.1f %s", float64(n)/float64(base), unit)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func validateBatch(list []FileInfo) (int64, error) {
	if len(list) == 0 || len(list) > MaxFiles {
		return 0, errFiles
	}
	var total int64
	names := map[string]bool{}
	for _, item := range list {
		s := item.Name
		if len(s) == 0 || len(s) > 220 || !utf8.ValidString(s) || strings.HasPrefix(s, ".") ||
			strings.HasSuffix(s, ".") || strings.TrimSpace(s) != s || strings.ContainsAny(s, `/\:*?"<>|`) ||
			strings.IndexFunc(s, func(c rune) bool {
				return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c)
			}) >= 0 {
			return 0, errNames
		}
		key := strings.ToUpper(s)
		stem, _, _ := strings.Cut(key, ".")
		stem = strings.TrimSpace(stem)
		switch stem {
		case "NUL", "AUX", "CON", "PRN", "CONIN$", "CONOUT$":
			return 0, errNames
		}
		if key == "DESKTOP.INI" || key == "AUTORUN.INF" {
			return 0, errNames
		}
		r := []rune(stem)
		if len(r) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && strings.ContainsRune("0123456789¹²³", r[3]) {
			return 0, errNames
		}
		if names[key] {
			return 0, errNames
		}
		names[key] = true
		if item.Size < 0 || item.Size > MaxBatch-total {
			return 0, errFiles
		}
		total += item.Size
	}
	return total, nil
}

// Only the local sender has paths. The wire format contains base names
// and sizes, never an instruction to open a path on the other computer.
type fileSource struct {
	path string
	info os.FileInfo
}

func inspectDrop(paths []string) ([]FileInfo, []fileSource, error) {
	if len(paths) == 0 || len(paths) > MaxFiles {
		return nil, nil, errFiles
	}
	var files []FileInfo
	var local []fileSource
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) {
			return nil, nil, errFiles
		}
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			return nil, nil, errFiles
		}
		files = append(files, FileInfo{filepath.Base(p), st.Size()})
		local = append(local, fileSource{p, st})
	}
	_, err := validateBatch(files)
	return files, local, err
}
func (s fileSource) check(f *os.File) bool {
	st, e := f.Stat()
	return e == nil && os.SameFile(st, s.info) && st.Mode().IsRegular() && st.Size() == s.info.Size() && st.ModTime().Equal(s.info.ModTime())
}

type upload struct {
	sources []fileSource
	in      *os.File
	left    int64
	index   int
}

func (u *upload) close() {
	if u.in != nil {
		u.in.Close()
		u.in = nil
	}
}
func (u *upload) read(buf []byte) (int, error) {
	for u.index < len(u.sources) {
		src := u.sources[u.index]
		if u.in == nil {
			f, err := os.Open(src.path)
			if err != nil {
				return 0, errLocal
			}
			u.in = f
			if !src.check(f) {
				return 0, errLocal
			}
			u.left = src.info.Size()
		}
		n, e := io.ReadFull(u.in, buf[:min(int64(len(buf)), u.left)])
		if e != nil {
			return 0, errLocal
		}
		u.left -= int64(n)
		if u.left == 0 {
			if !src.check(u.in) {
				return 0, errLocal
			}
			u.close()
			u.index++
		}
		if n != 0 {
			return n, nil
		}
	}
	return 0, io.EOF
}

// A fresh, private directory isolates each accepted batch. Data is staged
// under locally generated names until the entire stream is verified.
type download struct {
	desktop bool
	dir     string
	root    *os.Root
	files   []FileInfo
	owned   []string
	out     *os.File
	index   int
	left    int64
}

func newDownload(base string, files []FileInfo) (*download, error) {
	return openBatch(base, files, false)
}
func newDesktopDownload(base string, files []FileInfo) (*download, error) {
	return openBatch(base, files, true)
}
func openBatch(base string, files []FileInfo, desktop bool) (*download, error) {
	if _, err := validateBatch(files); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(base) || os.MkdirAll(base, 0700) != nil {
		return nil, errStore
	}
	prefix := time.Now().Format("2006-01-02 150405") + "-"
	if desktop {
		prefix = ".LinkDesk-"
	}
	dir, err := os.MkdirTemp(base, prefix)
	if err != nil {
		return nil, errStore
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		os.Remove(dir)
		return nil, errStore
	}
	d := &download{dir: dir, root: root, files: files, desktop: desktop}
	if err := d.write(nil); err != nil {
		d.discard()
		return nil, err
	}
	return d, nil
}
func (d *download) discard() {
	if d == nil || d.root == nil {
		return
	}
	if d.out != nil {
		d.out.Close()
	}
	for _, n := range d.owned {
		d.root.Remove(n)
	}
	d.root.Close()
	d.root = nil
	os.Remove(d.dir)
}
func part(i int) string { return fmt.Sprintf(".ld-%02d.part", i) }
func (d *download) write(data []byte) error {
	for d.index < len(d.files) {
		if d.out == nil {
			p := part(d.index)
			f, e := d.root.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return errStore
			}
			d.owned = append(d.owned, p)
			d.out = f
			d.left = d.files[d.index].Size
		}
		if d.left > 0 {
			if len(data) == 0 {
				return nil
			}
			n, e := d.out.Write(data[:min(d.left, int64(len(data)))])
			if e != nil || n == 0 {
				return errStore
			}
			d.left -= int64(n)
			data = data[n:]
		}
		if d.left == 0 {
			if d.out.Sync() != nil || d.out.Close() != nil {
				return errStore
			}
			d.out = nil
			d.index++
		}
	}
	if len(data) > 0 {
		return errStore
	}
	return nil
}
func (d *download) finish() error {
	if d.index != len(d.files) {
		return errStore
	}
	if d.desktop {
		return d.publishDesktop()
	}
	for i, item := range d.files {
		// Link is exclusive: an independently created file is never replaced.
		if d.root.Link(part(i), item.Name) != nil {
			return errStore
		}
		d.owned = append(d.owned, item.Name)
	}
	for i := range d.files {
		if d.root.Remove(part(i)) != nil {
			return errStore
		}
	}
	d.root.Close()
	d.root = nil
	return nil
}

// The receiver alone chooses the destination. Publish verified parts by
// creating new directory entries, retrying collisions without replacing data.
func (d *download) publishDesktop() error {
	root, err := os.OpenRoot(filepath.Dir(d.dir))
	if err != nil {
		return errStore
	}
	defer root.Close()
	created := map[string]string{}
	for i, item := range d.files {
		src := filepath.Join(filepath.Base(d.dir), part(i))
		ext := filepath.Ext(item.Name)
		stem := strings.TrimSuffix(item.Name, ext)
		name := item.Name
		for n := 2; ; n++ {
			err = root.Link(src, name)
			if err == nil {
				created[name] = part(i)
				break
			}
			if !errors.Is(err, os.ErrExist) || n > 1000 {
				for dest, temp := range created {
					a, e := root.Lstat(dest)
					b, f := d.root.Stat(temp)
					if e == nil && f == nil && os.SameFile(a, b) {
						root.Remove(dest)
					}
				}
				return errStore
			}
			name = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
	}
	d.discard()
	return nil
}
