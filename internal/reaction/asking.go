package reaction

import (
	"context"
	"errors"
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
)

// asking is what is asked for of every commit of the task.
type asking struct {
	task   *taskmodel.Task
	person string
	wanted []want
	asked  []want   // the part of wanted that the project and the tier ask for
	all    []Record // of the task, before this plan
	codex  bool     // see Planner.Codex
	did    *result
}

// asking reads it. No wanted = nothing is asked for, and err says why when the tier
// is the reason. fix: it is about work that answers a back. pending is ErrTierPending
// when only the project's wish is known.
func (p *Planner) asking(ctx context.Context, t *taskmodel.Task, person string, fix bool) (a *asking, pending, err error) {
	a = &asking{task: t, person: person, did: &result{}}
	a.wanted, _, pending = p.wanted(ctx, t)
	a.asked = slices.Clip(a.wanted)
	if fix && (pending == nil || errors.Is(pending, ErrTierPending)) {
		a.wanted = withCheck(a.wanted)
	}
	if len(a.wanted) == 0 || (pending != nil && !errors.Is(pending, ErrTierPending)) {
		a.wanted = nil
		return a, nil, pending
	}
	if a.codex, err = p.codexReads(ctx, t, person, a.wanted); err != nil {
		return a, nil, err
	}
	if a.all, err = p.Store.ByTask(ctx, t.ID); err != nil {
		return a, nil, err
	}
	a.all = counted(a.all)
	return a, pending, nil
}
