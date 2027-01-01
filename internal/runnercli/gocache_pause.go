package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
)

// warmPauseFile holds the time before which no warm-up begins, so a restart keeps the pause.
func warmPauseFile(dataDir string) string {
	return filepath.Join(dataDir, "gocache", "warm-not-before")
}

// pauseWarm sets and stores the pause after a stop. The caller holds Loop.mu, so an older
// time never overwrites a later one.
func (l *Loop) pauseWarm() {
	l.warmNotBefore, l.warmPauseRead = l.clock().Add(warmPause), true
	l.storeWarmPause()
}

func (l *Loop) storeWarmPause() {
	path := warmPauseFile(l.Cfg.DataDir)
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(l.warmNotBefore.Format(time.RFC3339Nano)), 0o600)
	}
	if err != nil {
		l.Log.Warn("the pause of the go cache warm-up is not saved", zap.Error(err))
	}
}

// loadWarmPause reads the stored pause once, when the runner starts. No file or a broken one
// means no pause; a time too far ahead counts as a full pause from now. The caller holds Loop.mu.
func (l *Loop) loadWarmPause() {
	if l.warmPauseRead {
		return
	}
	l.warmPauseRead = true
	b, err := os.ReadFile(warmPauseFile(l.Cfg.DataDir)) //nolint:gosec // the runner's own state file
	if err != nil {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
	if err != nil {
		return
	}
	l.warmNotBefore = at
	if latest := l.clock().Add(warmPause); at.After(latest) {
		l.warmNotBefore = latest
		l.storeWarmPause() // else each restart would count the pause anew
	}
}
