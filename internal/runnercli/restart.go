package runnercli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"
)

// ErrRestart ends serve so launchd starts it again (exit code 75, which
// launchd treats as a failure and restarts): the new binary takes over
// after the runs in progress finished (HERO-180).
var ErrRestart = errors.New("restart requested")

// RestartExitCode is what `iamhero runner serve` exits with on ErrRestart.
const RestartExitCode = 75

// restartFile is the request `iamhero runner install` leaves for serve.
// It lives next to the config, not in the data dir: on the Mac the data
// dir is on an external volume where removing that file hung in the kernel
// (2026-11-30, likely a file-access hook), for the agent and for rm alike.
// dataDir is used only when the config folder cannot be found.
func restartFile(dataDir string) string {
	if p, err := ConfigPath(); err == nil {
		return filepath.Join(filepath.Dir(p), "restart.request")
	}
	return filepath.Join(dataDir, "restart.request")
}

// RequestRestart asks a running serve to drain and restart.
func RequestRestart(dataDir string) error {
	if err := os.MkdirAll(filepath.Dir(restartFile(dataDir)), 0o700); err != nil {
		return fmt.Errorf("restart request dir: %w", err)
	}
	return os.WriteFile(restartFile(dataDir), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func restartRequested(dataDir string) bool {
	_, err := os.Stat(restartFile(dataDir))
	return err == nil
}

// draining reports whether a restart was asked for; once no run is left it
// removes the request and returns done=true.
func (l *Loop) draining() (drain, done bool) {
	if !restartRequested(l.Cfg.DataDir) {
		return false, false
	}
	l.mu.Lock()
	n := l.active
	l.mu.Unlock()
	if n > 0 {
		return true, false
	}
	if err := os.Remove(restartFile(l.Cfg.DataDir)); err != nil && !os.IsNotExist(err) {
		// Exiting now would come back to the same request and restart
		// again and again: keep serving and say why (HERO-180 review).
		l.Log.Warn("restart request cannot be removed: not restarting", zap.Error(err))
		return false, false
	}
	return true, true
}

// CopySelf puts the running binary at dst through a temp file and a rename.
// Copying over a running binary in place makes macOS kill it (its signed
// pages change: exit 137); a rename gives the new file a new inode and the
// old process keeps the old one.
func CopySelf(dst string) error {
	src, err := os.Executable()
	if err != nil {
		return fmt.Errorf("own path: %w", err)
	}
	if real, rerr := filepath.EvalSymlinks(src); rerr == nil {
		src = real
	}
	if real, rerr := filepath.EvalSymlinks(dst); rerr == nil {
		dst = real // install through a symlink replaces its target
	}
	if src == dst {
		return nil // already running from the installed path
	}
	in, err := os.Open(src) //nolint:gosec // our own executable
	if err != nil {
		return fmt.Errorf("open own binary: %w", err)
	}
	defer in.Close()                                             //nolint:errcheck // read-only
	if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil { //nolint:gosec // a bin folder
		return fmt.Errorf("bin dir: %w", err)
	}
	// A fresh temp name in the same folder (two installs at once never
	// share it), synced before the rename so a crash leaves the old binary
	// or the whole new one (HERO-180 review).
	out, err := os.CreateTemp(filepath.Dir(dst), ".iamhero-*")
	if err != nil {
		return fmt.Errorf("temp binary: %w", err)
	}
	tmp := out.Name()
	defer os.Remove(tmp) //nolint:errcheck // gone after the rename; cleans up a failed copy
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close() //nolint:errcheck // the copy error is the one to report
		return fmt.Errorf("copy binary: %w", err)
	}
	if err = out.Chmod(0o755); err != nil { //nolint:gosec // an executable
		_ = out.Close() //nolint:errcheck // the chmod error is the one to report
		return fmt.Errorf("chmod binary: %w", err)
	}
	if err = out.Sync(); err != nil {
		_ = out.Close() //nolint:errcheck // the sync error is the one to report
		return fmt.Errorf("sync binary: %w", err)
	}
	if err = out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	return os.Rename(tmp, dst)
}

// BinPath is where install puts the runner: ~/.local/bin/iamhero.
func BinPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, ".local", "bin", "iamhero"), nil
}
