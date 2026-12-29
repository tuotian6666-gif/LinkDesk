package main

import (
	"encoding/json"
	"errors"
	"linkdesk/link"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
)

type settings struct {
	link.Layout
	Edge, Swap, Reverse, Auto bool
	Quick                     bool
	Rules                     []link.Rule
}

func defaults() settings {
	return settings{Layout: link.Layout{Side: link.Right}, Edge: true, Swap: true, Auto: true, Quick: true}
}

var options = defaults()
var published atomic.Pointer[settings]
var configFile string
var saveWarning string

func publish() {
	copy := options
	copy.Rules = slices.Clone(options.Rules)
	published.Store(&copy)
}
func readConfig(path string) (settings, error) {
	s := defaults()
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	if len(b) > 131072 || json.Unmarshal(b, &s) != nil || !s.Valid() || len(s.Rules) > 256 {
		return defaults(), errors.New("invalid settings")
	}
	for i, r := range s.Rules {
		if !r.Valid() {
			return defaults(), errors.New("invalid rule")
		}
		for _, prev := range s.Rules[:i] {
			if prev.SameSource(r) {
				return defaults(), errors.New("duplicate rule")
			}
		}
	}
	return s, nil
}
func loadConfig() {
	dir, e := os.UserConfigDir()
	if e == nil {
		configFile = filepath.Join(dir, "LinkDesk", "settings-v2.json")
		options, e = readConfig(configFile)
	}
	if e != nil {
		saveWarning = "无法读取偏好设置，已使用默认值"
	}
	publish()
}
func writeConfig(path string, s settings) error {
	if path == "" {
		return errors.New("settings unavailable")
	}
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	dir := filepath.Dir(path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".settings-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func commit() {
	publish()
	saveWarning = ""
	if writeConfig(configFile, options) != nil {
		saveWarning = "本次修改仅在当前窗口生效，设置保存失败"
	}
	update()
}
