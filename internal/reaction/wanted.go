package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

type want struct {
	tasktier.Reaction
	source string
	any    bool // Record.AnyModel
}

// wanted lists the reviews to ask for, one per kind: when the project and the
// tier both ask for a check, one record holds what either of them holds. With
// ErrTierPending it returns what the project asks for. gates: tiers may hold.
func (p *Planner) wanted(ctx context.Context, t *taskmodel.Task) (out []want, gates bool, err error) {
	every, err := p.Settings.ReviewEvery(ctx, t.ProjectID)
	if err != nil {
		return nil, false, fmt.Errorf("read the review setting: %w", err)
	}
	if every {
		out = append(out, want{Reaction: tasktier.Reaction{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth}, source: SourceProject})
	}
	rs, gates, err := p.Tiers.Reactions(ctx, t)
	if errors.Is(err, ErrTierPending) {
		return out, gates, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("read the tier's reactions: %w", err)
	}
	for _, r := range rs {
		if !gates {
			r.Holds = tasktier.HoldsNone
		}
		i := slices.IndexFunc(out, func(w want) bool { return w.Review == r.Review })
		if i < 0 {
			out = append(out, want{Reaction: r, source: SourceTier})
			continue
		}
		out[i].Holds = Strictest(out[i].Holds, r.Holds)
	}
	return out, gates, nil
}
