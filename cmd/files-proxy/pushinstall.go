package main

import (
	"flag"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

// pushLabel is the launchd label of the mirror service on a source machine.
const pushLabel = "dev.iamhero.files-push"

func pushPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", pushLabel+".plist"), nil
}

// pushPlist is the launchd agent that runs `files-proxy push run` for the
// given arguments: started at login, restarted after a crash, logging to
// logFile. No secret is in it: the token stays in the 0600 state file.
func pushPlist(exe string, runArgs []string, logFile string) string {
	esc := html.EscapeString
	args := "<string>" + esc(exe) + "</string><string>push</string><string>run</string>"
	for _, a := range runArgs {
		args += "<string>" + esc(a) + "</string>"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + pushLabel + `</string>
	<key>ProgramArguments</key>
	<array>` + args + `</array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>` + esc(logFile) + `</string>
	<key>StandardErrorPath</key><string>` + esc(logFile) + `</string>
</dict>
</plist>
`
}

// pushInstall writes the launchd agent and loads it. The arguments after
// the flags are those of `push run` (--dir, --include ...), checked here by
// parsing them with the same flag set, so a typo fails now, not at login.
func pushInstall(args []string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("push install writes a launchd agent and works on macOS only; elsewhere run `files-proxy push run ...` from systemd or cron (push run --once)")
	}
	if err := checkRunArgs(args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find own path: %w", err)
	}
	p, err := pushPlistPath()
	if err != nil {
		return err
	}
	logFile := filepath.Join(filepath.Dir(pushStateFile()), "push.log")
	if err = os.MkdirAll(filepath.Dir(logFile), 0o700); err != nil {
		return fmt.Errorf("log dir: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // LaunchAgents is a normal user folder
		return fmt.Errorf("LaunchAgents dir: %w", err)
	}
	if err = os.WriteFile(p, []byte(pushPlist(exe, args, logFile)), 0o644); err != nil { //nolint:gosec // launchd reads it
		return fmt.Errorf("write plist: %w", err)
	}
	target := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("launchctl", "bootout", target+"/"+pushLabel).Run()                              //nolint:errcheck,gosec // not loaded yet is fine
	if out, lerr := exec.Command("launchctl", "bootstrap", target, p).CombinedOutput(); lerr != nil { //nolint:gosec // fixed command, our own plist
		return fmt.Errorf("launchctl bootstrap: %w: %s", lerr, out)
	}
	fmt.Printf("mirroring is running as %s; log: %s\nstop it with: files-proxy push uninstall\n", pushLabel, logFile)
	return nil
}

// pushUninstall stops the agent and removes its file. Mirrored files stay on
// the host.
func pushUninstall() error {
	p, err := pushPlistPath()
	if err != nil {
		return err
	}
	_ = exec.Command("launchctl", "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+pushLabel).Run() //nolint:errcheck,gosec // not loaded is fine
	if err = os.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove plist: %w", err)
	}
	fmt.Println("mirroring stopped; files already on the host stay")
	return nil
}

// checkRunArgs parses install's arguments as `push run` would.
func checkRunArgs(args []string) error {
	fs := flag.NewFlagSet("push install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.String("dir", "", "")
	var inc, exc list
	fs.Var(&inc, "include", "")
	fs.Var(&exc, "exclude", "")
	fs.Int64("max-file-mb", 0, "")
	fs.String("state", "", "")
	fs.Duration("rescan", 0, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.Lookup("dir").Value.String() == "" || len(inc) == 0 {
		return fmt.Errorf("push install needs --dir and at least one --include, the same as push run")
	}
	return nil
}
