package updater

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

func targetPath() (string, error) { return os.Executable() }
func prepare(_ context.Context, c *candidate, data []byte, stage string) (string, error) {
	if !validWindows(data, c.tag) {
		return "", errVerify
	}
	p := filepath.Join(stage, windowsAsset)
	if os.WriteFile(p, data, 0700) != nil {
		return "", errWrite
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, data) {
		return "", errVerify
	}
	return p, nil
}
func launch(target string) error {
	cmd := exec.Command(target)
	cmd.Dir = filepath.Dir(target)
	if err := cmd.Start(); err != nil {
		return err
	}
	cmd.Process.Release()
	return nil
}
