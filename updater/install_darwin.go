package updater

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func targetPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(p)))
	if filepath.Ext(app) != ".app" || filepath.Join(app, "Contents", "MacOS", "LinkDesk") != p || strings.Contains(app, "/AppTranslocation/") {
		return "", errWrite
	}
	return app, nil
}

func prepare(ctx context.Context, c *candidate, data []byte, stage string) (string, error) {
	app, err := unpackMac(data, stage)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	plist := filepath.Join(app, "Contents", "Info.plist")
	for key, want := range map[string]string{"CFBundleIdentifier": "local.linkdesk.receiver", "CFBundleExecutable": "LinkDesk", "CFBundleShortVersionString": strings.TrimPrefix(c.tag, "v")} {
		value, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", plist).Output()
		if err != nil || strings.TrimSpace(string(value)) != want {
			return "", errVerify
		}
	}
	if exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "--all-architectures", app).Run() != nil {
		return "", errVerify
	}
	return app, nil
}

func launch(target string) error {
	return exec.Command("/usr/bin/open", "-n", target, "--args", "--after-update").Run()
}
