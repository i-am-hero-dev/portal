package assignnotify

import (
	"context"
	"sync"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
)

// Starter hands a notice to whatever sends it (a Temporal workflow).
type Starter interface {
	Start(ctx context.Context, n Notice) error
}

// Watcher is the task watcher that turns changes into notices. It is created
// early, so the task and comment services can be built with it, and given its
// Starter later, once the Temporal client exists; with none it does nothing
// (Temporal is off, as in dev without the waiter).
type Watcher struct {
	mu      sync.RWMutex
	starter Starter
	log     *zap.Logger
}

var _ task.Watcher = (*Watcher)(nil)

// NewWatcher creates a watcher with no sender yet.
func NewWatcher(log *zap.Logger) *Watcher { return &Watcher{log: log} }

// Use installs the sender.
func (w *Watcher) Use(s Starter) {
	w.mu.Lock()
	w.starter = s
	w.mu.Unlock()
}

// TaskChanged implements task.Watcher. A failure is logged and never fails the
// change that already happened.
func (w *Watcher) TaskChanged(ctx context.Context, c task.Change) {
	w.mu.RLock()
	s := w.starter
	w.mu.RUnlock()
	if s == nil {
		return
	}
	n, ok := Decide(ctx, c)
	if !ok {
		return
	}
	if err := s.Start(ctx, n); err != nil {
		logctx.L(ctx, w.log).Warn("assignee notice not started", zap.String("task", n.TaskKey), zap.String("kind", string(n.Kind)), zap.Error(err))
	}
}
