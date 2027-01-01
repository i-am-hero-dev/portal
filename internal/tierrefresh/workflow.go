// Package tierrefresh keeps the stored reads of .iamhero/tier.yaml up to date
// in the background: one Temporal workflow per repo, started by a push to its
// default branch, when a project gets another repo, when a tenant binds the
// GitHub App, and once a day for every repo that a project uses.
package tierrefresh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName      = "tierrefresh.repo"
	DailyWorkflowName = "tierrefresh.daily"
	refreshActivity   = "tierrefresh.read_and_store"
	startAllActivity  = "tierrefresh.start_all"
	// againSignal asks for a read that starts after it.
	againSignal = "again"
	scheduleID  = "tier-refresh-daily"
	dailyCron   = "20 4 * * *" // UTC
)

// WorkflowID is one id per repo, so a repo never has two refreshes at once.
func WorkflowID(repo string) string { return "tier-refresh-" + strings.ToLower(repo) }

// Workflow refreshes the rows of repo. Every start is also a signal: those that
// arrive during a read, however many, cause one more read after it, so the last
// push is always covered.
func Workflow(ctx workflow.Context, repo string) error {
	again := workflow.GetSignalChannel(ctx, againSignal)
	// The waits add up to about half an hour; a rate limit sets its own wait.
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute, MaximumAttempts: 10,
		},
	})
	for {
		for again.ReceiveAsync(nil) { //nolint:revive // the read below covers all that came so far
		}
		err := workflow.ExecuteActivity(actx, refreshActivity, repo).Get(actx, nil)
		if !again.ReceiveAsync(nil) {
			return err
		}
	}
}

// Daily starts the refresh of every repo in use. It catches what no push told
// us: a lost webhook, or a project that has no row yet.
func Daily(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 30 * time.Second, MaximumAttempts: 5},
	})
	return workflow.ExecuteActivity(ctx, startAllActivity).Get(ctx, nil)
}

// Register registers the workflows and activities on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(Daily, workflow.RegisterOptions{Name: DailyWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, repo string) error {
		return a.Refresh(ctx, repo)
	}, activity.RegisterOptions{Name: refreshActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		return a.StartAll(ctx)
	}, activity.RegisterOptions{Name: startAllActivity})
}

// EnsureSchedule creates the daily schedule once; an existing one stays.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{CronExpressions: []string{dailyCron}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: scheduleID + "-run", Workflow: DailyWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: time.Hour,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create tier refresh schedule: %w", err)
	}
	return nil
}

// Starter asks for the refresh of a repo.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter starts workflows on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// Start starts the repo's refresh, or makes the running one read once more.
func (s *Starter) Start(ctx context.Context, repo string) error {
	_, err := s.tc.SignalWithStartWorkflow(ctx, WorkflowID(repo), againSignal, nil,
		client.StartWorkflowOptions{TaskQueue: s.queue}, WorkflowName, strings.ToLower(repo))
	if err != nil {
		return fmt.Errorf("start tier refresh of %s: %w", repo, err)
	}
	return nil
}
