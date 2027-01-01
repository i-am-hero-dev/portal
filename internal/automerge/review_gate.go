package automerge

import (
	"context"
	"fmt"
	"slices"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/guardpaths"
	"iamhero.dev/pkg/logctx"
)

// reviewGate holds a merge every other rule allows, and the start of the checks, until
// a review said ok to the head. A missing one is waited for: its ok judges the PR again. A back, or a
// review that nobody could do, blocks the head: a new commit or another review
// helps, and a person can merge on GitHub. Without a gate nothing is merged.
func (a *Activity) reviewGate(ctx context.Context, in Input, t *taskmodel.Task, pr *PRState, d Decision) (Decision, error) {
	if d.Action != ActionMerge && d.Action != ActionStartCI && d.Action != ActionRerun {
		// The checks may still run: that an ok does not count is known before they end.
		if a.Reviews != nil && d.Action != ActionIgnore {
			if err := a.Reviews.Weigh(ctx, t, in.Repo, in.SHA); err != nil {
				logctx.L(ctx, a.Log).Warn("automerge: the reviews of the head are not weighed yet", zap.String("task", t.Key), zap.Error(err))
			}
		}
		return d, nil
	}
	if a.Reviews == nil {
		return Decision{Action: ActionBlock, Reason: "the reviews of the head cannot be read on this server"}, nil
	}
	// Before the reviews are judged: what comes while they are changes the version.
	version, err := a.Reviews.Version(ctx, t.ID)
	if err != nil {
		return d, fmt.Errorf("read the version of the reviews: %w", err)
	}
	h, err := a.Reviews.MergeHold(ctx, t, in.Repo, in.SHA, slices.ContainsFunc(pr.Files, guardpaths.AgentText))
	if err != nil {
		return d, fmt.Errorf("read the reviews of the head: %w", err)
	}
	switch {
	case h.Why == "":
		d.reviews, d.headOK = version, true
		return d, nil
	case h.Settled:
		return Decision{Action: ActionBlock, Reason: h.Why, headOK: h.HeadOK}, nil
	}
	return Decision{Action: ActionWait, Reason: h.Why, headOK: h.HeadOK}, nil
}
