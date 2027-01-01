package service

import (
	"context"
	"slices"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

var _ reaction.Tiers = (*Service)(nil)

// Reactions lists the reviews the task's effective tiers ask for, one per kind
// with the strictest hold, and whether the project's gates are on. While the
// diff of a hand-over or the tier file is read it returns ErrTierPending. A tier
// that cannot be known asks for nothing: the close and merge gates hold such a
// task for a person anyway.
func (s *Service) Reactions(ctx context.Context, t *model.Task) (rs []tasktier.Reaction, gates bool, err error) {
	has, err := s.hasRepo(ctx, t)
	if err != nil || !has {
		return nil, false, err
	}
	active, view, err := s.snapshot(ctx, t)
	if err != nil {
		return nil, false, err
	}
	if active.Reading || active.Behind {
		return nil, active.Gates, reaction.ErrTierPending // the file may ask for something else now
	}
	if !slices.ContainsFunc(active.Set, func(t tasktier.Tier) bool { return len(t.Reactions) > 0 }) {
		return nil, active.Gates, nil // nothing to wait for
	}
	e := &view.Effective
	if e.From != tasktier.FromOwner && t.Tier != nil && t.Tier.Actual.State == tasktier.StatePending {
		return nil, active.Gates, reaction.ErrTierPending
	}
	if !e.Known {
		return nil, active.Gates, nil
	}
	for _, name := range e.Names {
		tier, _ := active.Set.Find(name)
		for _, r := range tier.Reactions {
			i := slices.IndexFunc(rs, func(o tasktier.Reaction) bool { return o.Review == r.Review })
			if i < 0 {
				rs = append(rs, r)
				continue
			}
			rs[i].Holds = reaction.Strictest(rs[i].Holds, r.Holds)
		}
	}
	return rs, active.Gates, nil
}
