// Package temporal starts the QA rounds of finished epics. An event about a task only asks
// for a look at its epic; the look compares the epic with its last round and decides. So an
// event may come twice, late or in another order, and one that is lost is made up for by
// the sweep.
package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "epicqa.rounds"
	ActivityName = "epicqa.look"
	// lookSignal asks for a look that starts after it.
	lookSignal = "look"
)

const (
	// walkEvery is how often a round that walks is looked at: a run that died tells nobody.
	walkEvery = time.Minute
	// laterEvery is how often an epic is looked at that waits for a budget, or for a
	// service that fails.
	laterEvery = 10 * time.Minute
)

// Input names the epic. What it is now is read again at every look.
type Input struct {
	TenantID string `json:"tenantID"`
	EpicID   string `json:"epicID"`
	// Person is whose machine walks: who made the last change. "" when nobody is known.
	Person string `json:"person,omitempty"`
}

// Activity looks at an epic.
type Activity struct {
	// On is false while no round starts by itself: a workflow from before ends then.
	On   bool
	Look func(ctx context.Context, epicID bson.ObjectID, person string) (string, error)
}

// Run returns what the epic waits for, see service.Rounds.Look.
func (a *Activity) Run(ctx context.Context, in Input) (string, error) {
	id, err := bson.ObjectIDFromHex(in.EpicID)
	if err != nil || in.TenantID == "" {
		return "", temporal.NewNonRetryableApplicationError("bad input", "BadInput", err)
	}
	if !a.On {
		return service.LookOver, nil
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "epic-qa", Type: actor.TypeSystem, Name: "epic-qa"})
	state, err := a.Look(ctx, id, in.Person)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return service.LookOver, nil // the epic was deleted
	}
	if err != nil {
		return "", fmt.Errorf("look at the epic %s: %w", in.EpicID, err)
	}
	return state, nil
}

// Workflow looks until the epic waits for nothing. There is one per epic; a signal has it
// look again at once.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 10},
	})
	asked := workflow.GetSignalChannel(ctx, lookSignal)
	for {
		for { // the look below covers all that came so far
			var next Input
			if !asked.ReceiveAsync(&next) {
				break
			}
			if next.Person != "" { // the sweep and GitHub name nobody
				in.Person = next.Person
			}
		}
		var state string
		err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &state)
		if temporal.IsCanceledError(err) || refused(err) {
			return err
		}
		wait := laterEvery
		switch {
		case err != nil: // a round may be walking, so it does not give up
			workflow.GetLogger(ctx).Warn("the epic is looked at again later", "error", err)
		case state == service.LookWalking:
			wait = walkEvery
		case state != service.LookLater && asked.Len() == 0:
			return nil
		}
		if _, err = workflow.AwaitWithTimeout(ctx, wait, func() bool { return asked.Len() > 0 }); err != nil {
			return fmt.Errorf("wait before the next look at the epic: %w", err)
		}
		if asked.Len() == 0 && workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
		}
	}
}

// refused: no retry can help.
func refused(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.NonRetryable()
}

// Register registers the workflows and their activities on the waiter's worker.
func Register(w worker.Registry, a *Activity, s *Sweep, f *Filing) {
	w.RegisterWorkflowWithOptions(FileWorkflow, workflow.RegisterOptions{Name: FileName})
	w.RegisterActivityWithOptions(f.Link, activity.RegisterOptions{Name: linkActivity})
	w.RegisterActivityWithOptions(f.Write, activity.RegisterOptions{Name: fileActivity})
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: SweepName})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: sweepActivity})
	w.RegisterWorkflowWithOptions(ScanWorkflow, workflow.RegisterOptions{Name: ScanName})
	w.RegisterActivityWithOptions(s.Scan, activity.RegisterOptions{Name: scanActivity})
}

// Signaler starts or signals a workflow; client.Client is one.
type Signaler interface {
	SignalWithStartWorkflow(ctx context.Context, workflowID, signalName string, signalArg any, options client.StartWorkflowOptions, workflow any, workflowArgs ...any) (client.WorkflowRun, error)
}

// Starter asks for a look.
type Starter struct {
	TC    Signaler
	Queue string
}

// Ask has the epic of the tenant looked at.
func (s *Starter) Ask(ctx context.Context, tenantID string, epicID bson.ObjectID, person string) error {
	in := Input{TenantID: tenantID, EpicID: epicID.Hex(), Person: person}
	id := "epic-qa-" + in.EpicID
	if _, err := s.TC.SignalWithStartWorkflow(ctx, id, lookSignal, in, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in); err != nil {
		return fmt.Errorf("ask for a look at the epic %s: %w", in.EpicID, err)
	}
	return nil
}
