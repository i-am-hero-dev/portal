package runnercli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// On Linux the runner is a systemd user service (HERO-199), the launchd
// agent's twin: `<exe> serve`, restarted after a failure exit (a
// drain restart exits 75), not after a clean stop such as a revoked token.

const systemdUnit = "iamhero-runner.service"

func unitPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, ".config", "systemd", "user", systemdUnit), nil
}

// unitFile is the service; PATH is the installing shell's, so git, gh and
// docker resolve as they do for the owner.
func unitFile(exe, path string) string {
	return `[Unit]
Description=iamhero runner (agent runs of iamhero tasks)
After=network-online.target

[Service]
ExecStart=` + exe + ` serve
Environment=PATH=` + path + `
Restart=on-failure
RestartSec=10
StandardOutput=append:` + LogPath() + `
StandardError=append:` + LogPath() + `

[Install]
WantedBy=default.target
`
}

func installSystemd(exe, dataDir string) (p string, drained bool, err error) {
	p, err = unitPath()
	if err != nil {
		return "", false, err
	}
	// Keep the PATH of an installed unit, as on macOS: install from another
	// shell must not count as a new unit and restart away a run in
	// progress (HERO-180 review).
	path := os.Getenv("PATH")
	have, rerr := os.ReadFile(p) //nolint:gosec // our own unit
	if rerr == nil {
		if m := unitPathRe.FindSubmatch(have); m != nil {
			path = string(m[1])
		}
	}
	want := unitFile(exe, path)
	if rerr == nil && sameDefinition(string(have), want, " runner serve\n", " serve\n") && systemctl("is-active", "--quiet", systemdUnit) == nil {
		return p, true, RequestRestart(dataDir) // same unit, running: drain, then restart
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // a normal user folder
		return "", false, fmt.Errorf("systemd user dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(LogPath()), 0o700); err != nil {
		return "", false, fmt.Errorf("logs dir: %w", err)
	}
	if err := os.WriteFile(p, []byte(want), 0o644); err != nil { //nolint:gosec // systemd reads it
		return "", false, fmt.Errorf("write unit: %w", err)
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", systemdUnit}, {"restart", systemdUnit}} {
		if err := systemctl(args...); err != nil {
			return "", false, err
		}
	}
	return p, false, nil
}

// unitPathRe finds the PATH of an installed unit.
var unitPathRe = regexp.MustCompile(`(?m)^Environment=PATH=(.*)$`)

func uninstallSystemd() (string, error) {
	p, err := unitPath()
	if err != nil {
		return "", err
	}
	if err := systemctl("disable", "--now", systemdUnit); err != nil {
		fmt.Fprintln(os.Stderr, "note:", err) // not installed: nothing to stop
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return p, fmt.Errorf("remove unit: %w", err)
	}
	return p, systemctl("daemon-reload")
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput() //nolint:gosec // fixed arguments
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
