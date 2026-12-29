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
	Quick, Shake              bool
	Hot                       switchKey
	Rules                     []link.Rule
}

func defaults() settings {
	return settings{Layout: link.Layout{Side: link.Right}, Edge: true, Swap: true, Auto: true, Quick: true, Hot: defaultSwitch()}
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
	if !s.Hot.valid() {
		s.Hot = defaultSwitch()
	}
	// Older versions allowed binding the newly reserved emergency chord.
	s.Rules = slices.DeleteFunc(s.Rules, func(r link.Rule) bool { return link.Reserved(r.From, r.Mods) })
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
	sendPreferences(false)
	update()
}

func (s settings) shared() link.Preferences {
	return link.Preferences{Layout: s.Layout, Edge: s.Edge, Quick: s.Quick, Reverse: s.Reverse,
		Swap: s.Swap, Shake: s.Shake, Auto: s.Auto, Hot: link.Shortcut(s.Hot)}
}

// Accessed on the window thread. The hook retains its entry snapshot until
// the next handoff so changing a shortcut can never strand the current user.
var sharedPrefs *link.PreferenceSync
var revision int32

func bindPreferences(p *link.PreferenceSync) {
	sharedPrefs, revision = p, 0
	ui("KillTimer", mainWindow, 50)
	if p != nil {
		if ui("SetTimer", mainWindow, 50, 25, 0) == 0 {
			end()
			return
		}
		sendPreferences(false)
	}
}
func sendPreferences(conflict bool) {
	if sharedPrefs == nil || stage != online {
		return
	}
	revision++
	u := link.PreferenceUpdate{Preferences: published.Load().shared(), Revision: revision}
	if saveWarning != "" {
		u.Result = link.SessionOnly
	}
	if conflict {
		u.Result = link.Conflict
	}
	if !sharedPrefs.Send(u) {
		end()
	}
}
func pollPreferences() {
	if stage != online {
		return
	}
	if u, ok := sharedPrefs.Poll(); ok {
		applyPreferences(u)
	}
}
func applyPreferences(u link.PreferenceUpdate) {
	if stage != online || sharedPrefs == nil {
		return
	}
	if u.Revision != revision || dragging || learning.Load() || !u.Valid() {
		sendPreferences(true)
		return
	}
	oldShake := options.Shake
	options.Layout, options.Edge, options.Quick = u.Layout, u.Edge, u.Quick
	options.Swap, options.Reverse, options.Shake, options.Auto = u.Swap, u.Reverse, u.Shake, u.Auto
	options.Hot = switchKey(u.Hot)
	if oldShake != options.Shake {
		configureLocator()
	}
	commit()
}
