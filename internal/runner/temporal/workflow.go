// Package temporal holds the run workflow (HERO-156): one workflow per run,
// "run-<id>", that ends a run whose machine went quiet. The run record in
// MongoDB is the source of truth; runner reports change it through the hub
// API, and the workflow only enforces the deadlines:
//
//	queued     no machine took it within LeaseTimeout      -> failed
//	preparing / running / waiting: no heartbeat for BeatTimeout -> failed
//	exited     not cleaned up within CleanupTimeout        -> failed
//	           (an orchestrator run: OrchestratorCleanup)
//
// The hub signals the workflow when a run's state changes, so it reacts at
// once; heartbeats are not signalled (they only move lastBeatAt), which
// keeps the history small for runs that last hours.
package temporal

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/runner/model"
)

// Names registered on the worker.
const (
	WorkflowName      = "runner.run"
	CheckActivityName = "runner.check-run"
	// SignalChanged carries the run's new state (a string).
	SignalChanged = "run-changed"
)

// Deadlines of a run.
const (
	LeaseTimeout   = 10 * time.Minute
	BeatTimeout    = 90 * time.Second
	CleanupTimeout = 10 * time.Minute
	// LeaseAckTimeout: a leased run the runner never reported on goes back
	// to the queue after this (HERO-180).
	LeaseAckTimeout = 20 * time.Second
	// checkEvery is how often the workflow looks at a run between signals.
	checkEvery = 30 * time.Second
	// checksPerRun bounds the history: after this many checks the workflow
	// continues as new (~4 hours at 30 s).
	checksPerRun = 500
)

// Input is the workflow and activity input. TenantID is explicit: an
// activity has no session to take it from.
type Input struct {
	TenantID string `json:"tenantID"`
	RunID    string `json:"runID"`
}

// CheckResult says whether the run is over (ended normally or by a deadline).
type CheckResult struct {
	Over bool `json:"over"`
}

// Workflow is the run workflow.
type Workflow struct{}

// Register registers the workflow on a worker.
func (w *Workflow) Register(wr worker.Registry) {
	wr.RegisterWorkflowWithOptions(w.Execute, workflow.RegisterOptions{Name: WorkflowName})
}

// Execute checks the run, then waits for a state change or checkEvery, until
// the run is over.
func (w *Workflow) Execute(ctx workflow.Context, in Input) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute},
	})
	changed := workflow.GetSignalChannel(ctx, SignalChanged)
	for range checksPerRun {
		var res CheckResult
		if err := workflow.ExecuteActivity(actx, CheckActivityName, in).Get(ctx, &res); err != nil {
			return fmt.Errorf("check run %s: %w", in.RunID, err)
		}
		if res.Over {
			return nil
		}
		tctx, cancel := workflow.WithCancel(ctx)
		sel := workflow.NewSelector(ctx)
		waiting := false
		sel.AddReceive(changed, func(c workflow.ReceiveChannel, _ bool) {
			var state string
			c.Receive(ctx, &state)
			waiting = state == model.RunWaiting
		})
		sel.AddFuture(workflow.NewTimer(tctx, checkEvery), func(workflow.Future) {})
		sel.Select(ctx)
		cancel()
		if waiting {
			notifyWaiting(ctx, in)
		}
	}
	return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
}

// notifyWaiting pushes "an agent is waiting for you" once the run reports
// waiting (HERO-235). A push that cannot be sent never fails the run's
// workflow: it only enforces deadlines, and the owner sees the waiting run in
// the app anyway. The activity itself is idempotent per waiting transition.
func notifyWaiting(ctx workflow.Context, in Input) {
	if workflow.GetVersion(ctx, waitingPushVersion, workflow.DefaultVersion, 1) < 1 {
		return
	}
	nctx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 45 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	if err := workflow.ExecuteActivity(nctx, NotifyWaitingActivityName, in).Get(ctx, nil); err != nil {
		workflow.GetLogger(ctx).Warn("waiting push failed", "run", in.RunID, "error", err.Error())
	}
}
