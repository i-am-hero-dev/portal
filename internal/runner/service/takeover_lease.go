package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
)

// leasable is what only the runner that asks can settle, after startable: a
// hosted session opens on the computer its person works at now. They may have
// chosen another one while the run was queued.
func (s *Runs) leasable(ctx context.Context, rn *model.Runner, q *model.Run) error {
	if !q.OpensHandOff() {
		return nil
	}
	on := *q
	on.RunnerID, on.RunnerName = &rn.ID, rn.Name
	return s.atPersonsComputer(ctx, &on, q.TakeOverBy, "")
}
