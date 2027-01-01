package runnercli

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// warmStopWait is the longest a run waits for the warm-up box to end.
const warmStopWait = 30 * time.Second

// warmPause keeps a stopped warm-up from beginning again at once.
const warmPause = 10 * time.Minute

// warmRun is the one warm-up that goes on. Loop.mu guards by and deadline; stays is written
// before done closes and read after.
type warmRun struct {
	cancel   context.CancelFunc
	done     chan struct{}
	freeGB   float64 // memory free before the box, 0 if unread
	by       string  // who stopped it, "" while nobody did
	deadline time.Time
	stays    bool // its box could not be removed
}

// warmStop is what a caller of stopWarm waits for; zero deadline: no warm-up went on.
type warmStop struct {
	wait     func() // returns when the box is gone, at the deadline at the latest
	deadline time.Time
}

// warmIfDue starts the Go cache warm-up the upkeep marked due, beside the lease loop. It begins
// only while no run is active: the box needs memory a run would use, so a run that needs a box
// stops it (stopWarm). A run's own cache folder is no sign of a run, the active count is.
func (l *Loop) warmIfDue(ctx context.Context) bool {
	ws := l.workspace()
	warm := l.WarmGoCache
	if warm == nil {
		warm = ws.WarmGoCache
	}
	free := 0.0
	if l.Doctor != nil && l.Doctor.FreeMemGB != nil {
		if gb, err := l.Doctor.FreeMemGB(); err == nil {
			free = gb
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loadWarmPause()
	if l.active > 0 || l.warm != nil || l.clock().Before(l.warmNotBefore) || !ws.warmDue.CompareAndSwap(true, false) {
		return false
	}
	ctx, cancel := context.WithCancel(ctx)
	w := &warmRun{cancel: cancel, done: make(chan struct{}), freeGB: free}
	l.warm = w
	go l.runWarm(ctx, w, warm)
	return true
}

func (l *Loop) runWarm(ctx context.Context, w *warmRun, warm func(context.Context) []MirrorResult) {
	defer close(w.done)
	defer w.cancel()
	began := l.clock()
	l.Log.Info("go cache warm-up begins")
	for _, m := range warm(ctx) {
		w.stays = w.stays || m.BoxStays
		l.Log.Info("go cache upkeep", zap.String("mirror", m.Mirror), zap.Bool("done", m.Done), zap.String("why", m.Reason))
	}
	l.mu.Lock()
	// by: a stop that has not cancelled yet counts too.
	stopped := w.by != "" || ctx.Err() != nil
	if stopped {
		l.Work.warmDue.Store(true)
		l.pauseWarm()
	}
	l.warm = nil
	l.mu.Unlock()
	l.Log.Info("go cache warm-up ended", zap.Bool("stopped", stopped), zap.Duration("took", l.clock().Sub(began)))
}

// stopWarm cancels the warm-up that goes on and returns the wait for its box to
// be gone. It does not block, so the lease loop may call it.
func (l *Loop) stopWarm(by string) warmStop {
	l.mu.Lock()
	w := l.warm
	if w == nil {
		l.mu.Unlock()
		return warmStop{wait: func() {}}
	}
	first := w.by == ""
	if first {
		limit := l.warmWait
		if limit == 0 {
			limit = warmStopWait
		}
		w.by, w.deadline = by, utc.Now().Add(limit)
		l.pauseWarm() // now too: the runner may exit before the warm-up ends
	}
	deadline := w.deadline
	l.mu.Unlock()
	if first {
		l.Log.Info("go cache warm-up stopped", zap.String("by", by))
		w.cancel()
	}
	return warmStop{deadline: deadline, wait: func() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-w.done:
			if !w.stays {
				return
			}
		case <-timer.C:
		}
		l.Log.Warn("the container of the go cache warm-up still runs", zap.String("waited", by))
	}}
}

// warming reports whether a warm-up goes on.
func (l *Loop) warming() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.warm != nil
}

// withBoxMemory is the free memory the gate of the loop counts with. What the box holds comes
// back when a run stops it, so it counts as free, but never more than was free before the box.
// A Codex run does not stop it: that one run is leased on the same count.
func (l *Loop) withBoxMemory(free float64) float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.warm == nil || l.warm.by != "" {
		return free
	}
	return max(free, min(free+warmGoCacheGB, l.warm.freeGB))
}

// clock is the time the pause between warm-ups is measured with.
func (l *Loop) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return utc.Now()
}
