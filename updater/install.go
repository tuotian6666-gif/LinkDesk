package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errWrite = errors.New("无法写入应用所在文件夹。请将邻键移到自己有写入权限的本地文件夹后重试。")

func install(ctx context.Context, c *candidate, data []byte) error {
	target, err := targetPath()
	if err != nil {
		return errWrite
	}
	parent := filepath.Dir(target)
	// Keep the staging area and the old executable on the same volume.
	dir, err := os.MkdirTemp(parent, "LinkDesk-backup-"+Version+"-")
	if err != nil {
		return errWrite
	}
	stage := filepath.Join(dir, "new")
	backup := filepath.Join(dir, filepath.Base(target))
	defer func() {
		// Never recursively remove the directory containing the backup.
		if _, e := os.Lstat(backup); os.IsNotExist(e) {
			os.RemoveAll(stage)
			os.Remove(dir)
		} else {
			os.Remove(stage)
		}
	}()
	if os.Mkdir(stage, 0700) != nil {
		return errWrite
	}
	fresh, err := prepare(ctx, c, data, stage)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return replace(target, fresh, backup, launch)
}

func replace(target, fresh, backup string, start func(string) error) error {
	old, err := os.Lstat(target)
	if err != nil || old.Mode()&os.ModeSymlink != 0 {
		return errWrite
	}
	if _, e := os.Lstat(backup); !os.IsNotExist(e) {
		return errWrite
	}
	if os.Rename(target, backup) != nil {
		return errWrite
	}
	recovery := fmt.Errorf("未能恢复原位置。旧版仍保存在\n%s", backup)
	if os.Rename(fresh, target) != nil {
		if os.Rename(backup, target) != nil {
			return recovery
		}
		return errWrite
	}
	if start(target) != nil {
		if os.Rename(target, fresh) != nil || os.Rename(backup, target) != nil {
			return recovery
		}
		return errors.New("新版未能启动，已恢复旧版。请检查系统权限。")
	}
	return nil
}

func validWindows(data []byte, tag string) bool {
	p, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return false
	}
	defer p.Close()
	h, ok := p.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || h.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI || p.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return false
	}
	section := p.Section(".rsrc")
	if section == nil || uint64(section.Size) > uint64(len(data)) {
		return false
	}
	b, err := section.Data()
	return err == nil && bytes.Contains(b, []byte(`name="LinkDesk"`)) &&
		bytes.Contains(b, []byte(`version="`+strings.TrimPrefix(tag, "v")+`.0"`))
}

// Decode only the five files LinkDesk ships. Never use an untrusted archive
// path as a destination, extract symlinks, or execute a downloaded script.
func unpackMac(data []byte, stage string) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	expected := map[string]os.FileMode{
		"Info.plist": 0644, "MacOS/LinkDesk": 0755, "Resources/linkdesk.icns": 0644,
		"Resources/NOTICE.txt": 0644, "_CodeSignature/CodeResources": 0644,
	}
	if err != nil || len(z.File) != len(expected) {
		return "", errVerify
	}
	app := filepath.Join(stage, "LinkDesk.app")
	budget := uint64(128 << 20)
	for _, f := range z.File {
		rel, ok := strings.CutPrefix(f.Name, "LinkDesk.app/Contents/")
		mode, known := expected[rel]
		if !ok || !known || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > budget {
			return "", errVerify
		}
		delete(expected, rel)
		budget -= f.UncompressedSize64
		p := filepath.Join(app, "Contents", filepath.FromSlash(rel))
		if os.MkdirAll(filepath.Dir(p), 0755) != nil {
			return "", errWrite
		}
		r, e := f.Open()
		if e != nil {
			return "", errVerify
		}
		w, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if e != nil {
			r.Close()
			return "", errWrite
		}
		n, e := io.Copy(w, io.LimitReader(r, int64(f.UncompressedSize64)+1))
		rc, wc := r.Close(), w.Close()
		if e != nil || rc != nil || wc != nil || uint64(n) != f.UncompressedSize64 {
			return "", errVerify
		}
	}
	return app, nil
}
