package reaction

import (
	"context"
	"strconv"
	"time"

	"go.temporal.io/sdk/activity"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// quiet is how long a plan may fail without a word on the task. A try can take two
// minutes by itself, so the tries do not tell the time.
const quiet = 150 * time.Second

// waited is how long ago the plan was asked for, all its tries together.
func (k *Worker) waited(ctx context.Context) time.Duration {
	if k.sinceAsked != nil {
		return k.sinceAsked(ctx)
	}
	return utc.Now().Sub(activity.GetInfo(ctx).ScheduledTime)
}

// planWaits says on the task, once per hand-over, what a plan has been waiting for by now.
func (k *Worker) planWaits(ctx context.Context, in PlanInput, why error) error {
	ctx, t, err := k.planned(ctx, in)
	if err != nil || t == nil || taskmodel.IsClosed(t.Status) {
		return err
	}
	report, err := k.Planner.Reports.LastHandOver(ctx, t.ID)
	if err != nil {
		return err
	}
	moves := 0 // to review: the last report may be older than this hand-over
	for i := range t.StatusHistory {
		if t.StatusHistory[i].To == taskmodel.StatusReview {
			moves++
		}
	}
	of := strconv.Itoa(moves)
	if report != nil {
		of += "-" + report.ID.Hex()
	}
	return k.Effects.PlanWaits(ctx, t.ID, of, why.Error())
}
