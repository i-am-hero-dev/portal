package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	sdktemporal "go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/holds"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/service"
	"iamhero.dev/internal/secscan/tasks"
	"iamhero.dev/pkg/tenant"
)

const (
	scheduleID = "secscan-sweep"
	// sweepEvery is how long a scan that is due, or was just turned on, waits at most.
	sweepEvery = 10 * time.Minute
	// scanTime ends a scan that hangs; the next sweep starts it again. A scan stops
	// reading at readTime, so it can still store how far it came.
	scanTime = 12 * time.Hour
	readTime = 11 * time.Hour
)

// Starter starts a workflow; client.Client is one.
type Starter interface {
	ExecuteWorkflow(ctx context.Context, options client.StartWorkflowOptions, workflow any, args ...any) (client.WorkflowRun, error)
}

// Activities are the steps of the workflows.
type Activities struct {
	Scanner  *service.Scanner
	Filer    *tasks.Filer    // makes the tasks of the findings; nil: none are made
	Reader   *service.Reader // nil unless Scanner.CanAsk
	Holds    *holds.Sweeper  // holds the commits of findings; nil: none are held
	Teller   *tasks.Teller   // says on the finding's task how its hold ended; nil: nothing is said
	Temporal Starter
	Queue    string
}

func enter(ctx context.Context, in secscan.Input) (context.Context, bson.ObjectID, error) {
	id, err := bson.ObjectIDFromHex(in.ProjectID)
	if err != nil || in.TenantID == "" {
		return nil, id, sdktemporal.NewNonRetryableApplicationError("bad project", "BadInput", err)
	}
	return tenant.Set(ctx, in.TenantID), id, nil
}

func lastTry(ctx context.Context) bool { return activity.GetInfo(ctx).Attempt >= attempts }

// Begin says what the scan reads.
func (a *Activities) Begin(ctx context.Context, in secscan.Input) (*secscan.Plan, error) {
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	return a.Scanner.Begin(ctx, id)
}

// Pin fixes from where and up to where a repo is read.
func (a *Activities) Pin(ctx context.Context, in secscan.Input, repo string) (*secscan.Range, error) {
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := a.Scanner.Pin(ctx, in, id, repo)
	return r, later(err)
}

// List adds the commits of a pinned repo.
func (a *Activities) List(ctx context.Context, in secscan.Input, pinned secscan.Range) (*secscan.Range, error) {
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := a.Scanner.List(ctx, in, id, &pinned, lastTry(ctx))
	return r, later(err)
}

// Lasting says whether a person may go on after a range that was not read in full.
func (a *Activities) Lasting(ctx context.Context, in secscan.Input, unread secscan.Range) (*secscan.Range, error) { //nolint:gocritic // an activity takes values
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := a.Scanner.Lasting(ctx, in, id, &unread)
	return r, later(err)
}

// Read checks a batch of commits.
func (a *Activities) Read(ctx context.Context, in secscan.Input, b secscan.Batch) (*secscan.BatchResult, error) {
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := a.Scanner.Read(ctx, in, id, &b, lastTry(ctx))
	if errors.Is(err, secscan.ErrKey) { // only another configuration of the waiter helps
		return nil, sdktemporal.NewNonRetryableApplicationError(err.Error(), keyError, err)
	}
	return r, later(err)
}

// Move sets the checkpoint of a repo.
func (a *Activities) Move(ctx context.Context, in secscan.Input, r secscan.Range) error { //nolint:gocritic // an activity takes values
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return err
	}
	return a.Scanner.Move(ctx, id, &r)
}

// Finish stores the result and reports it.
func (a *Activities) Finish(ctx context.Context, in secscan.Input, r model.Result) error { //nolint:gocritic // an activity takes values
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return err
	}
	if r.Read != nil && a.Reader != nil {
		if err = a.Reader.Price(ctx, id, &r); err != nil {
			return err
		}
	}
	return a.Scanner.Finish(ctx, id, &r)
}

// StartDue starts the scans that are due. A project whose scan runs keeps that one.
func (a *Activities) StartDue(ctx context.Context) error {
	due, err := a.Scanner.Due(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, in := range due {
		_, err := a.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
			ID: WorkflowID(in.ProjectID), TaskQueue: a.Queue, WorkflowExecutionTimeout: scanTime,
			WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		}, WorkflowName, in)
		if err != nil {
			errs = append(errs, fmt.Errorf("start the scan of %s: %w", in.ProjectID, err))
		}
	}
	return errors.Join(errs...)
}

// later: GitHub said how long to wait, and asking earlier only prolongs the limit.
func later(err error) error {
	var limited interface{ RetryAfter() time.Duration }
	if errors.As(err, &limited) {
		return sdktemporal.NewApplicationErrorWithOptions(err.Error(), "RateLimited",
			sdktemporal.ApplicationErrorOptions{NextRetryDelay: limited.RetryAfter()})
	}
	return err
}

// EnsureSchedule creates the sweep's schedule once; an existing one stays.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:            scheduleID,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap:       enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery,
		Action: &client.ScheduleWorkflowAction{
			ID: scheduleID + "-run", Workflow: SweepWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the security scan schedule: %w", err)
	}
	return nil
}

// FileTasks makes the tasks of the findings that wait for one. Only counts leave the
// activity: no path, line or secret goes into the workflow history.
func (a *Activities) FileTasks(ctx context.Context) error {
	if a.Filer == nil {
		return nil
	}
	_, failed, err := a.Filer.FileWaiting(ctx)
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d findings got no task; a later sweep tries again", failed)
	}
	return nil
}

// HoldFindings holds the commits of the findings that must not ship, then says on their
// tasks how that ended. Only counts leave the activity.
func (a *Activities) HoldFindings(ctx context.Context) error {
	return errors.Join(a.hold(ctx), a.tell(ctx))
}

func (a *Activities) hold(ctx context.Context) error {
	if a.Holds == nil {
		return nil
	}
	failed, err := a.Holds.Sweep(ctx)
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d findings were not worked off for their hold; the next sweep tries again", failed)
	}
	return nil
}

func (a *Activities) tell(ctx context.Context) error {
	if a.Teller == nil {
		return nil
	}
	failed, err := a.Teller.TellWaiting(ctx)
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("outcome not told: %d findings; a later sweep tries again", failed)
	}
	return nil
}
