// Package refresh keeps the stored commits and checks of released branches up to
// date in the background: one Temporal workflow per repo, started by a push to
// the default branch, a finished check of one of its commits and a deploy marker,
// and once an hour for what no webhook told.
package refresh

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
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName       = "release.read"
	HourlyWorkflowName = "release.hourly"
	readActivity       = "release.read_branch"
	startAllActivity   = "release.start_all"
	againSignal        = "again"
	scheduleID         = "release-read-hourly"
	hourlyCron         = "40 * * * *"
	// maxReads keeps the history of a repo that is never quiet short.
	maxReads = 100
)

// WorkflowID is one id per repo, so a repo never has two reads at once.
func WorkflowID(repo string) string { return "release-read-" + strings.ToLower(repo) }

// Workflow reads the branch of repo. Every start is also a signal: those that
// arrive during a read, however many, cause one more read after it.
func Workflow(ctx workflow.Context, repo string) error {
	again := workflow.GetSignalChannel(ctx, againSignal)
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute, MaximumAttempts: 10,
		},
	})
	for n := 1; ; n++ {
		for again.ReceiveAsync(nil) { //nolint:revive // the read below covers all that came so far
		}
		err := workflow.ExecuteActivity(actx, readActivity, repo).Get(actx, nil)
		if !again.ReceiveAsync(nil) {
			return err
		}
		if n == maxReads {
			return workflow.NewContinueAsNewError(ctx, WorkflowName, repo)
		}
	}
}

// Hourly starts a read of every released repo.
func Hourly(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 30 * time.Second, MaximumAttempts: 5},
	})
	return workflow.ExecuteActivity(ctx, startAllActivity).Get(ctx, nil)
}

// Register registers the workflows and activities on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(Hourly, workflow.RegisterOptions{Name: HourlyWorkflowName})
	w.RegisterWorkflowWithOptions(LogWorkflow, workflow.RegisterOptions{Name: LogWorkflowName})
	w.RegisterActivityWithOptions(a.ReadLog, activity.RegisterOptions{Name: readLogActivity})
	w.RegisterActivityWithOptions(a.LogUnread, activity.RegisterOptions{Name: logUnreadActivity})
	w.RegisterActivityWithOptions(a.Read, activity.RegisterOptions{Name: readActivity})
	w.RegisterActivityWithOptions(a.StartAll, activity.RegisterOptions{Name: startAllActivity})
}

// EnsureSchedule creates the hourly schedule once; an existing one stays.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{CronExpressions: []string{hourlyCron}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: scheduleID + "-run", Workflow: HourlyWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: 30 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the hourly release read: %w", err)
	}
	return nil
}

// Starter asks for a read of a repo.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter starts workflows on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// startWait is how long a start may take that no request waits for.
const startWait = 10 * time.Second

// Later is Start for a request that a person waits for: a page does not depend on how
// fast another service answers. A start that fails, or that a restart of the server cuts off, is made up
// for by the hourly read.
func (s *Starter) Later(log *zap.Logger) func(ctx context.Context, repo string) {
	return func(ctx context.Context, repo string) {
		bg := logctx.Detach(ctx)
		go func() {
			sctx, cancel := context.WithTimeout(bg, startWait)
			defer cancel()
			if err := s.Start(sctx, repo); err != nil {
				logctx.L(bg, log).Warn("release: branch read not started", zap.String("repo", repo), zap.Error(err))
			}
		}()
	}
}

// Start starts the repo's read, or makes the running one read once more.
func (s *Starter) Start(ctx context.Context, repo string) error {
	_, err := s.tc.SignalWithStartWorkflow(ctx, WorkflowID(repo), againSignal, nil,
		client.StartWorkflowOptions{TaskQueue: s.queue}, WorkflowName, strings.ToLower(repo))
	if err != nil {
		return fmt.Errorf("start the release read of %s: %w", repo, err)
	}
	return nil
}
