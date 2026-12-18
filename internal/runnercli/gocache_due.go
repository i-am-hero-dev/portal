package runnercli

import (
	"context"

	"go.uber.org/zap"
)

// warmIfDue runs the Go cache warm-up the daily upkeep marked due, but only
// while no run is going, and reports whether it ran. It runs in the lease
// loop, which is one goroutine: while the warm-up builds, no run is
// leased, so a run and the warm-up box never share the memory. A run's own
// cache folder is no sign of a run (it is removed whenever the agent box
// goes down between tries), the loop's count of active runs is. A due
// warm-up waits for the runs to finish; hello is never held up by it.
func (l *Loop) warmIfDue(ctx context.Context) bool {
	ws := l.workspace()
	if !ws.warmDue.Load() {
		return false
	}
	l.mu.Lock()
	busy := l.active > 0
	l.mu.Unlock()
	if busy {
		return false
	}
	ws.warmDue.Store(false)
	warm := l.WarmGoCache
	if warm == nil {
		warm = ws.WarmGoCache
	}
	for _, m := range warm(ctx) {
		l.Log.Info("go cache upkeep", zap.String("mirror", m.Mirror), zap.Bool("done", m.Done), zap.String("why", m.Reason))
	}
	return true
}
