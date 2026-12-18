package service

import (
	"context"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// StagePending prepares the pending actual of hand-over gen on the task
// without writing it: the value and its history entry are set on t.Tier and on
// t.PendingTier, and the task storage stores them in the same update as the
// move to review. If that update fails nothing was written, so the earlier
// actual stays and no pending mark is left without a read behind it. A task
// whose project has no tier is left untouched.
func (s *Service) StagePending(ctx context.Context, t *model.Task, gen string) error {
	_, view, err := s.snapshot(ctx, t)
	if err != nil || !view.Effective.Applies {
		return err
	}
	a := tasktier.Actual{State: tasktier.StatePending, Gen: gen}
	if err = normalizeActual(&a, &view); err != nil {
		return err
	}
	a.ComputedAt = utc.Now()
	ch := tasktier.Change{
		Kind: tasktier.KindActual, Names: a.Names, State: a.State, By: tasktier.BySystem,
		Reason: "handed over, the diff is not read yet", SHAs: a.SHAs,
		At: a.ComputedAt, Source: view.Source, Version: view.Version,
	}
	if a.Version != "" {
		ch.Version = a.Version // an actual keeps the version its names were computed under
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	t.Tier.Actual = a
	t.Tier.History = append(t.Tier.History, ch)
	t.PendingTier = &tasktier.Staged{Actual: a, Change: ch}
	return nil
}
