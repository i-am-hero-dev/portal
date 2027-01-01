package reaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/utc"
)

// Names of the sweep on the waiter's main task queue.
const (
	PlanSweepName     = "reaction.plan_sweep"
	planSweepActivity = "reaction.plan_sweep_once"
	planSweepSchedule = "reaction-plan-sweep"
)

const (
	planSweepEvery = 5 * time.Minute
	// planLostAfter is longer than a plan that fails waits for its next try.
	planLostAfter = laterEvery + 2*time.Minute
)

// Sweeper starts the plans of tests that were asked for and that nobody works on: the hub
// stopped before it started one, or the workflow died. It also files the follow-ups of
// stored reviews that were not filed at once.
type Sweeper struct {
	// File files them; nil = nothing is filed.
	File func(ctx context.Context) error
	// Lost lists them; nil = nobody plans tests. A schedule from before may still run.
	Lost   func(ctx context.Context, before time.Time) ([]testtrain.Plan, error)
	Resume func(ctx context.Context, in PlanInput) error
	// Return sends back what was handed over again without a fix (task.ReturnBacks); nil = not here.
	Return func(ctx context.Context) error
}

// Run does both; what fails is tried by the next sweep and does not keep the other from it.
func (s *Sweeper) Run(ctx context.Context) error {
	err := s.startLost(ctx)
	for _, step := range []func(context.Context) error{s.File, s.Return} {
		if step != nil {
			err = errors.Join(err, step(ctx))
		}
	}
	return err
}

func (s *Sweeper) startLost(ctx context.Context) error {
	if s.Lost == nil {
		return nil
	}
	lost, err := s.Lost(ctx, utc.Now().Add(-planLostAfter))
	if err != nil {
		return err
	}
	var errs []error
	for i := range lost {
		in, ierr := lostInput(&lost[i])
		errs = append(errs, ierr, s.Resume(ctx, in))
	}
	return errors.Join(errs...)
}

// lostInput is everything that p was asked for, as the workflow puts it together. A note that
// cannot be read is an error, and the last hand-over is planned all the same.
func lostInput(p *testtrain.Plan) (in PlanInput, err error) {
	in = PlanInput{Person: p.TenantID, Asked: p.Asked}
	if n := len(p.Trains); n > 0 {
		in.Person = p.Trains[n-1].OwnerID
	}
	read := 0
	for _, w := range p.Wants {
		var next PlanInput
		if jerr := json.Unmarshal([]byte(w.Input), &next); jerr != nil {
			err = errors.Join(err, fmt.Errorf("read what task %s was asked for: %w", p.TaskID.Hex(), jerr))
			continue
		}
		next.Asked = w.N
		if read > 0 {
			next = next.withEarlier(&in)
		}
		in = next
		read++
	}
	in.TenantID, in.TaskID = p.TenantID, p.TaskID.Hex()
	return in, err
}

// PlanSweep runs one pass.
func PlanSweep(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, planSweepActivity).Get(ctx, nil)
}

// Register registers the sweep.
func (s *Sweeper) Register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(PlanSweep, workflow.RegisterOptions{Name: PlanSweepName})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: planSweepActivity})
}

// EnsurePlanSweep creates the schedule once; overlapping runs are skipped.
func EnsurePlanSweep(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: planSweepSchedule, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Spec: client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: planSweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: planSweepSchedule + "-run", Workflow: PlanSweepName, TaskQueue: queue, WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of the plan sweep: %w", err)
	}
	return nil
}
