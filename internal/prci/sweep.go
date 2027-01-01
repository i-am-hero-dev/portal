package prci

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	sweepWorkflow = "prci.sweep"
	sweepActivity = "prci.sweep_once"
	sweepSchedule = "prci-sweep"
	sweepEvery    = 5 * time.Minute
	// dueFor is how long a read that was asked for by an event may take before the sweep
	// asks again, and giveUp how old a mark may get: what fails for days is not tried for ever.
	dueFor = 2 * time.Minute
	giveUp = 3 * 24 * time.Hour
)

// DueRecords finds the records whose result of the checks is still due.
type DueRecords interface {
	// CIDueAnywhere returns the records of all tenants with a mark of that time.
	CIDueAnywhere(ctx context.Context, from, to time.Time) ([]model.Delivery, error)
}

// Sweep starts the reads that are still due: of an event whose start failed because
// Temporal was away, or that gave up while GitHub was. GitHub does not tell it again.
type Sweep struct {
	Records DueRecords
	Reads   delivery.CIResults
}

// Run writes nothing: the read takes the mark off. One that cannot be started does not
// stop the others.
func (s *Sweep) Run(ctx context.Context) error {
	now := utc.Now()
	from, to := now.Add(-giveUp), now.Add(-dueFor)
	recs, err := s.Records.CIDueAnywhere(ctx, from, to)
	if err != nil {
		return err
	}
	var failed []error
	for i := range recs {
		d := &recs[i]
		for j := range d.PRs {
			p := &d.PRs[j]
			if p.CIDue == nil || p.CIDue.At.Before(from) || !p.CIDue.At.Before(to) {
				continue
			}
			if err := s.Reads.Read(tenant.Set(ctx, d.TenantID), d.TaskID, p.Repo, p.HeadSHA); err != nil {
				failed = append(failed, fmt.Errorf("pull request %d of %s: %w", p.Number, d.TaskKey, err))
			}
		}
	}
	return errors.Join(failed...)
}

// SweepWorkflow runs one pass.
func SweepWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, sweepActivity).Get(ctx, nil)
}

// EnsureSweep creates the schedule once; overlapping runs are skipped.
func EnsureSweep(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepSchedule, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: sweepSchedule + "-run", Workflow: sweepWorkflow, TaskQueue: queue, WorkflowExecutionTimeout: sweepEvery,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of the reads that are due: %w", err)
	}
	return nil
}
