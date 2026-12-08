package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
)

// Notifier pushes "a run of this task changed" to open pages (the live
// hub's SSE, HERO-160).
type Notifier interface {
	RunChanged(tenantID, taskID string)
}

// SetNotifier enables live updates of the runs line.
func (s *Runs) SetNotifier(n Notifier) { s.notify = n }

// changed tells open task pages to re-fetch the runs line. Every state
// change goes through signal, which calls it.
func (s *Runs) changed(r *model.Run) {
	if s.notify != nil {
		s.notify.RunChanged(r.TenantID, r.TaskID.Hex())
	}
}

// Waiting lists the tenant's runs waiting for the owner (review page,
// sidebar badge).
func (s *Runs) Waiting(ctx context.Context) ([]*model.Run, error) {
	return s.cfg.Runs.Waiting(ctx)
}
