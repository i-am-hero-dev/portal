package tierlabel

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	sweepName     = "tier-labels-sweep"
	sweepActivity = "tier-labels-sweep-once"
	sweepEvery    = 5 * time.Minute // each unmerged pull request costs one read of GitHub
)

// Sweep asks for a look at every pull request that is not merged. It is what keeps the
// labels right: a trigger can be lost, and some changes of a tier have none (a pending
// mark, a changed set or default repo).
type Sweep struct {
	Records Records
	Tasks   Tasks
	Looks   delivery.LabelLooks
	Now     func() time.Time // nil: utc.Now
}

// Run makes one pass. What fails for one task does not stop the others.
func (s *Sweep) Run(ctx context.Context) error {
	recs, err := s.Records.LabelTargets(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for i := range recs {
		due, err := s.due(tenant.Set(ctx, recs[i].TenantID), &recs[i])
		if due {
			err = errors.Join(err, s.Looks.Look(ctx, recs[i].TenantID, recs[i].TaskID))
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// due reports whether the record needs a look. One with a pull request open as far as
// known, or with a task that is not finished, on every pass; the rest once a day.
func (s *Sweep) due(ctx context.Context, rec *model.Delivery) (bool, error) {
	prs := pullRequests(rec)
	for _, pr := range prs {
		if i := prOf(rec, pr); i >= 0 && rec.PRs[i].State == model.PROpen {
			return true, nil
		}
	}
	if len(prs) == 0 {
		return false, nil
	}
	if s.slot(rec.TaskID) {
		return true, nil
	}
	t, err := s.Tasks.FindByID(ctx, rec.TaskID)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the task: %w", err)
	}
	return !finished(t), nil
}

// slot reports whether this pass is the one of the day for the task, which keeps the
// reads of GitHub for finished work spread and bounded.
func (s *Sweep) slot(id bson.ObjectID) bool {
	now := utc.Now
	if s.Now != nil {
		now = s.Now
	}
	const passes = uint64(24 * time.Hour / sweepEvery)
	h := fnv.New64a()
	_, _ = h.Write(id[:]) // a hash never fails to write
	return h.Sum64()%passes == uint64(now().Unix())/uint64(sweepEvery/time.Second)%passes
}

// SweepWorkflow runs one pass.
func SweepWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, sweepActivity).Get(ctx, nil)
}

// Register registers the sweep.
func (s *Sweep) Register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: sweepName})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: sweepActivity})
}

// EnsureSweep creates the schedule once; overlapping runs are skipped.
func EnsureSweep(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepName, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action:        &client.ScheduleWorkflowAction{ID: sweepName + "-run", Workflow: sweepName, TaskQueue: queue, WorkflowExecutionTimeout: sweepEvery},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of the tier label sweep: %w", err)
	}
	return nil
}
