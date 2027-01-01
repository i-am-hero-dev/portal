package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// restarted is a runner that starts on the data folder, with the warm-up due.
func restarted(data string, at *time.Time) *Loop {
	cfg := &Config{DataDir: data, MaxRuns: 2}
	l := &Loop{Cfg: cfg, Log: zap.NewNop(), Work: &Workspace{Cfg: cfg, Reg: NewRegistry(data), Now: func() time.Time { return *at }},
		WarmGoCache: func(context.Context) []MirrorResult { return nil }, now: func() time.Time { return *at }}
	l.Work.warmDue.Store(true)
	return l
}

// begins says whether a warm-up starts now, and waits for one that did.
func begins(l *Loop) bool {
	ok := l.warmIfDue(context.Background())
	l.mu.Lock()
	w := l.warm
	l.mu.Unlock()
	if w != nil {
		<-w.done
	}
	return ok
}

func TestWarmPause_SurvivesARestart(t *testing.T) {
	t.Parallel()
	for name, ended := range map[string]bool{"before the warm-up ended": false, "after": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWarmRig(t, !ended)
			r.l.warmWait = 20 * time.Millisecond
			at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			r.l.mu.Lock()
			r.l.now = func() time.Time { return at }
			r.l.mu.Unlock()
			r.l.stopWarm("a restart").wait()

			now := at.Add(warmPause - time.Second)
			l := restarted(r.l.Cfg.DataDir, &now)
			require.False(t, begins(l), "too soon")
			now = at.Add(warmPause)
			l.active = 1
			require.False(t, begins(l), "a run is going")
			l.active = 0
			require.True(t, begins(l))
		})
	}
}

func TestWarmPause_Stored(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		stored string
		paused bool
	}{
		"none":              {"", false},
		"unreadable":        {"tomorrow", false},
		"past":              {at.Add(-time.Second).Format(time.RFC3339Nano), false},
		"an hour ahead":     {at.Add(time.Hour).Format(time.RFC3339Nano), true},
		"just under a full": {at.Add(warmPause - time.Second).Format(time.RFC3339Nano), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, now := t.TempDir(), at
			if c.stored != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(warmPauseFile(data)), 0o700))
				require.NoError(t, os.WriteFile(warmPauseFile(data), []byte(c.stored), 0o600))
			}
			l := restarted(data, &now)
			require.Equal(t, !c.paused, begins(l))
			if name == "an hour ahead" {
				b, err := os.ReadFile(warmPauseFile(data))
				require.NoError(t, err)
				require.Equal(t, at.Add(warmPause).Format(time.RFC3339Nano), string(b), "not counted anew at each start")
			}
			require.True(t, begins(restarted(t.TempDir(), &now)), "another data folder is not paused")
			if c.paused {
				now = at.Add(warmPause)
				require.True(t, begins(l), "never longer than one pause")
			}
		})
	}
}

// The pause counts from the end of the stopped warm-up, not only from the stop.
func TestWarmPause_TheEndRenewsIt(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, true)
	r.l.warmWait = 20 * time.Millisecond
	stoppedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func(at time.Time) {
		r.l.mu.Lock()
		defer r.l.mu.Unlock()
		r.l.now = func() time.Time { return at }
	}
	clock(stoppedAt)
	r.l.stopWarm("a restart").wait()
	r.l.mu.Lock()
	w := r.l.warm
	r.l.mu.Unlock()

	endedAt := stoppedAt.Add(3 * time.Minute)
	clock(endedAt)
	r.box.release <- struct{}{}
	<-w.done

	now := stoppedAt.Add(warmPause)
	l := restarted(r.l.Cfg.DataDir, &now)
	require.False(t, begins(l), "the pause of the stop is over, the one of the end is not")
	now = endedAt.Add(warmPause)
	require.True(t, begins(l))
}

// A stop that is recorded but has not cancelled yet counts when the warm-up ends.
func TestWarmPause_AStopBeforeItsCancel(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.l.mu.Lock()
	w := r.l.warm
	w.by = "test"
	r.l.mu.Unlock()
	r.box.release <- struct{}{}
	<-w.done
	require.True(t, r.l.Work.warmDue.Load(), "still due")
	require.FileExists(t, warmPauseFile(r.l.Cfg.DataDir))
}
