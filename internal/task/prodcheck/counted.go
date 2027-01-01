package prodcheck

import (
	"context"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/tenant"
)

// Runs starts a run of the checks; started is false when one was going already.
type Runs interface {
	Begin(ctx context.Context, tenantID, taskID string) (runID string, started bool, err error)
	// Going is the run of the task that has not ended, "" when none is.
	Going(ctx context.Context, taskID string) (runID string, err error)
}

// Allowance counts a use of the day and gives it back when nothing came of it.
type Allowance interface {
	Reserve(ctx context.Context, q entitlements.Quota) (giveBack func(context.Context), err error)
}

// Counted counts every run of the checks, whoever asks for it, against the plan's
// daily allowance: once per run, however many ask while it goes, and not when the
// start failed. With the allowance used up a run that goes is still joined; else the
// caller gets the plan error to show or log.
type Counted struct {
	Inner Runs
	Plan  Allowance
}

var _ task.ProdCheckStarter = Counted{}

// Start implements task.ProdCheckStarter.
func (c Counted) Start(ctx context.Context, tenantID, taskID string) (runID string, err error) {
	ctx = tenant.Set(ctx, tenantID)
	giveBack, err := c.Plan.Reserve(ctx, entitlements.QuotaProdChecks)
	if err != nil {
		if going, gerr := c.Inner.Going(ctx, taskID); gerr == nil && going != "" {
			return going, nil
		}
		return "", err
	}
	runID, started, err := c.Inner.Begin(ctx, tenantID, taskID)
	if err != nil || !started {
		giveBack(context.WithoutCancel(ctx))
	}
	return runID, err
}
