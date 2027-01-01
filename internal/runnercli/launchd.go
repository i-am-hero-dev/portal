package runnercli

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// LaunchdLabel is the launchd agent's label.
const LaunchdLabel = "dev.iamhero.runner"

// PlistPath is ~/Library/LaunchAgents/dev.iamhero.runner.plist.
func PlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist"), nil
}

// Plist is the agent definition: `<exe> serve`, restarted after a
// crash (not after a clean stop such as a revoked token), logs in the data
// file. The token is not in it: serve reads it from the keychain.
func Plist(exe, path string) string {
	esc := html.EscapeString
	log := LogPath()
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + LaunchdLabel + `</string>
	<key>ProgramArguments</key>
	<array><string>` + esc(exe) + `</string><string>serve</string></array>
	<key>EnvironmentVariables</key>
	<dict><key>PATH</key><string>` + esc(path) + `</string></dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key>
	<dict><key>SuccessfulExit</key><false/></dict>
	<key>ThrottleInterval</key><integer>10</integer>
	<key>ExitTimeOut</key><integer>90</integer>
	` + standardType + `
	<key>StandardOutPath</key><string>` + esc(log) + `</string>
	<key>StandardErrorPath</key><string>` + esc(log) + `</string>
</dict>
</plist>
`
}

// Install writes the agent for exe and (re)loads it.
//
// When the agent is already loaded with the same definition, the running
// serve is only asked to drain and restart (no run is cut off): the new
// binary at exe takes over once the runs in progress finished. drained is
// true in that case.
func Install(exe, dataDir string) (p string, drained bool, err error) {
	if runtime.GOOS == "linux" {
		return installSystemd(exe, dataDir)
	}
	p, err = PlistPath()
	if err != nil {
		return "", false, err
	}
	// Keep the PATH of an installed agent: running install from another
	// shell (another PATH) must not count as a new definition, which would
	// reload the agent at once and cut off a run in progress.
	path := os.Getenv("PATH")
	have, rerr := os.ReadFile(p) //nolint:gosec // our own plist
	if rerr == nil {
		if m := plistPathRe.FindSubmatch(have); m != nil {
			path = html.UnescapeString(string(m[1]))
		}
	}
	want := Plist(exe, path)
	domain := "gui/" + strconv.Itoa(os.Getuid())
	if rerr == nil && sameDefinition(withStandardType(string(have)), want, oldPlistArgs, newPlistArgs) && launchctl("print", domain+"/"+LaunchdLabel) == nil {
		return p, true, RequestRestart(dataDir)
	}
	return p, false, loadAgent(p, want, domain, LaunchdLabel)
}

// The agent used to run `iamhero serve`. A plist that differs only
// by that still counts as the same definition: the binary accepts both
// forms, and reloading would cut off a run in progress just to rename the
// command.
const (
	oldPlistArgs = "<string>runner</string><string>serve</string>"
	newPlistArgs = "<string>serve</string>"
)

// sameDefinition: have equals want, also after rewriting the older command
// form in have.
func sameDefinition(have, want, oldForm, newForm string) bool {
	return have == want || strings.Replace(have, oldForm, newForm, 1) == want
}

// loadAgent writes the definition and replaces the loaded agent with it.
func loadAgent(p, plist, domain, label string) (err error) {
	if err = os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // LaunchAgents is a normal user folder
		return fmt.Errorf("LaunchAgents dir: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(LogPath()), 0o700); err != nil {
		return fmt.Errorf("logs dir: %w", err)
	}
	if err = os.WriteFile(p, []byte(plist), 0o644); err != nil { //nolint:gosec // launchd reads it
		return fmt.Errorf("write plist: %w", err)
	}
	target := domain + "/" + label
	// Not loaded yet is fine; then wait until the old one is gone, because
	// launchd refuses to bootstrap a label that is still shutting down.
	if err = launchctl("bootout", target); err == nil {
		for i := 0; i < 40 && launchctl("print", target) == nil; i++ {
			time.Sleep(250 * time.Millisecond)
		}
	}
	for range 5 {
		if err = launchctl("bootstrap", domain, p); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}

// Uninstall unloads the agent and removes its plist; config and token stay.
func Uninstall() (string, error) {
	if runtime.GOOS == "linux" {
		return uninstallSystemd()
	}
	p, err := PlistPath()
	if err != nil {
		return "", err
	}
	if err := launchctl("bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+LaunchdLabel); err != nil && !strings.Contains(err.Error(), "No such process") {
		// Not loaded: nothing to stop. Removing the plist is what matters.
		fmt.Fprintln(os.Stderr, "note:", err)
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return p, fmt.Errorf("remove plist: %w", err)
	}
	return p, nil
}

func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// LogPath is ~/Library/Logs/iamhero-runner.log. Not in the data dir: launchd
// cannot open files on an external volume for a background agent without a
// privacy grant, and the agent then dies with EX_CONFIG before it runs at all.
func LogPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "/tmp/iamhero-runner.log"
	}
	if runtime.GOOS == "linux" {
		return filepath.Join(home, ".local", "state", "iamhero-runner.log")
	}
	return filepath.Join(home, "Library", "Logs", "iamhero-runner.log")
}

// plistPathRe finds the PATH value in an installed plist.
var plistPathRe = regexp.MustCompile(`<key>PATH</key><string>([^<]*)</string>`)
