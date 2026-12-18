// Package clisetup holds the machine-side setup steps of the iamhero
// plugin that need code rather than instructions: today, adding the iamhero
// channel to Claude Code's managed settings so `--channels` accepts it
// without the development-channels confirmation.
package clisetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Marketplace and Plugin name the iamhero plugin as Claude Code's
// allowedChannelPlugins lists it.
const (
	Marketplace = "iamhero"
	Plugin      = "iamhero"
)

// officialChannels are the Anthropic channel plugins. Setting
// allowedChannelPlugins replaces Anthropic's default list, so they are
// added too, keeping them working.
var officialChannels = []string{"telegram", "discord", "imessage", "fakechat"}

// ManagedSettingsPath is where Claude Code reads machine-wide managed
// settings on this OS.
func ManagedSettingsPath() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode/managed-settings.json", nil
	case "linux":
		return "/etc/claude-code/managed-settings.json", nil
	}
	return "", fmt.Errorf("managed settings: unsupported OS %s", runtime.GOOS)
}

// entry is one allowedChannelPlugins item.
type entry struct {
	Marketplace string `json:"marketplace"`
	Plugin      string `json:"plugin"`
}

// MergeAllowlist returns the managed settings in current (may be empty)
// with channelsEnabled set and the iamhero plugin (plus the official
// channels, when the list is new) in allowedChannelPlugins. Every other
// key is kept as it was. changed is false when nothing had to be added.
func MergeAllowlist(current []byte) (out []byte, changed bool, err error) {
	doc := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(current)) > 0 {
		if uerr := json.Unmarshal(current, &doc); uerr != nil {
			return nil, false, fmt.Errorf("managed settings are not a JSON object: %w", uerr)
		}
	}
	var enabled bool
	if raw, ok := doc["channelsEnabled"]; ok {
		_ = json.Unmarshal(raw, &enabled) //nolint:errcheck // a non-bool is replaced by true below
	}
	var list []entry
	_, hadList := doc["allowedChannelPlugins"]
	if hadList {
		if uerr := json.Unmarshal(doc["allowedChannelPlugins"], &list); uerr != nil {
			return nil, false, fmt.Errorf("allowedChannelPlugins is not a list of {marketplace, plugin}: %w", uerr)
		}
	} else {
		// A new list replaces Anthropic's default: keep the official ones.
		for _, p := range officialChannels {
			list = append(list, entry{Marketplace: "claude-plugins-official", Plugin: p})
		}
	}
	has := false
	for _, e := range list {
		if e.Marketplace == Marketplace && e.Plugin == Plugin {
			has = true
		}
	}
	if enabled && hadList && has {
		return current, false, nil
	}
	if !has {
		list = append(list, entry{Marketplace: Marketplace, Plugin: Plugin})
	}
	doc["channelsEnabled"] = json.RawMessage("true")
	b, err := json.Marshal(list)
	if err != nil {
		return nil, false, fmt.Errorf("encode allowlist: %w", err)
	}
	doc["allowedChannelPlugins"] = b
	out, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, false, fmt.Errorf("encode managed settings: %w", err)
	}
	return append(out, '\n'), true, nil
}

// WriteAllowlist merges the allowlist into the managed settings file at
// path, writing through a temporary file and a rename. It needs root on
// both macOS and Linux; the setup skill runs it with sudo.
func WriteAllowlist(path string) (changed bool, err error) {
	current, err := os.ReadFile(path) //nolint:gosec // fixed system path from ManagedSettingsPath
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	out, changed, err := MergeAllowlist(current)
	if err != nil || !changed {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a settings folder Claude Code must read
		return false, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".iamhero-tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil { //nolint:gosec // managed settings are world-readable by design
		return false, fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return false, fmt.Errorf("replace %s: %w", path, err)
	}
	return true, nil
}

// Allowed reports whether the managed settings file at path already enables
// channels and lists the iamhero plugin. Reading needs no root, so the setup
// skill checks with it before asking for sudo.
func Allowed(path string) (bool, error) {
	current, err := os.ReadFile(path) //nolint:gosec // fixed system path from ManagedSettingsPath
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	_, changed, err := MergeAllowlist(current)
	return err == nil && !changed, err
}
