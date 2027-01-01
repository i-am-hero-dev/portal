package reaction

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// PlanInput names a task whose last hand-over is to be reviewed.
type PlanInput struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Person   string `json:"person"`
	Head     *Head  `json:"head,omitempty"`
	// Fixes are what nobody handed over, see Pushed.
	Fixes []Fix `json:"fixes,omitempty"`
	// OnlyFixes: nothing was handed over, so the last report is not looked at.
	OnlyFixes bool `json:"onlyFixes,omitempty"`
	// Asked is the number of the note that its tests have to be planned, see Starter.Ask.
	Asked int64 `json:"asked,omitempty"`
	// Unplanned: the workflow that ran before this one could not plan it.
	Unplanned bool `json:"unplanned,omitempty"`
}

// PlanWorkflow creates the records and starts their reviews. The commit may be
// pushed a little after the report, so a missing one is looked for again. While the
// reviews have no money left the review of an epic waits here.
func PlanWorkflow(ctx workflow.Context, in PlanInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 10 * time.Second, BackoffCoefficient: 2, MaximumInterval: 2 * time.Minute, MaximumAttempts: 10},
	})
	again := workflow.GetSignalChannel(ctx, planSignal)
	// unknown: the last plan failed, and the tests of its commits are still to be planned.
	unknown := in.Unplanned
	in.Unplanned = false
	for {
		// What was asked for before this look is answered by it.
		for first := !unknown; ; first = false {
			var next PlanInput
			if !again.ReceiveAsync(&next) {
				break
			}
			if !first {
				next = next.withEarlier(&in)
			}
			in = next
		}
		var later bool
		unknown = false
		if err := workflow.ExecuteActivity(ctx, planActivity, in).Get(ctx, &later); err != nil {
			later = true // it does not say how the epic went; to ask again changes nothing
			var app *temporal.ApplicationError
			why := err.Error()
			if errors.As(err, &app) {
				why = app.Message()
			}
			if serr := workflow.ExecuteActivity(ctx, planFailedActivity, in, why).Get(ctx, &unknown); serr != nil {
				return fmt.Errorf("say that no review started: %w", serr)
			}
		}
		for later {
			asked, err := workflow.AwaitWithTimeout(ctx, laterEvery, func() bool { return again.Len() > 0 })
			if err != nil {
				return fmt.Errorf("wait for the review of the epic: %w", err)
			}
			if asked || unknown { // the plan looks at the epic too
				break
			}
			if err = workflow.ExecuteActivity(ctx, epicActivity, in).Get(ctx, &later); temporal.IsCanceledError(err) || gone(err) {
				return err
			} else if err != nil {
				workflow.GetLogger(ctx).Warn("the review of an epic is asked for again", "error", err)
			}
		}
		if again.Len() > 0 {
			continue
		}
		if !unknown {
			return nil
		}
		if workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			in.Unplanned = true
			return workflow.NewContinueAsNewError(ctx, PlanWorkflowName, in)
		}
	}
}

// patience is the try at which the commits that are on GitHub stop waiting for
// one that is not: about two and a half minutes after the first.
const patience = 5

// plan reports whether the review of the epic has to be asked for again later.
func (k *Worker) plan(ctx context.Context, in PlanInput) (bool, error) {
	turn, err := k.beginTests(ctx, &in) // before anything is read
	later := false
	if err == nil {
		later, err = k.planAll(ctx, &in, turn)
	}
	var app *temporal.ApplicationError
	final := errors.As(err, &app) && app.NonRetryable()
	if err != nil && !final && (activity.GetInfo(ctx).Attempt >= patience || k.waited(ctx) >= quiet) {
		say, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // the try may have used up its time
		defer cancel()
		if serr := k.planWaits(say, in, err); serr != nil {
			return later, errors.Join(err, serr)
		}
	}
	return later, err
}

// planFailed says on the task why nothing was planned, and reports whether to try again: a
// failure is no result of a test, so without a plan no review of the commits may start.
func (k *Worker) planFailed(ctx context.Context, in PlanInput, why string) (again bool, err error) {
	ctx, t, err := k.planned(ctx, in)
	if err != nil || t == nil {
		return false, err
	}
	if again, err = k.holdsTests(ctx, t, &in); err != nil {
		return false, err
	}
	return again, k.Effects.NotPlanned(ctx, t.ID, why, again)
}

func (k *Worker) planAll(ctx context.Context, in *PlanInput, turn int64) (bool, error) {
	ctx, t, err := k.planned(ctx, *in)
	if err != nil {
		return false, err
	}
	if t == nil || taskmodel.IsClosed(t.Status) { // back in review it is asked for again
		return false, k.settleTests(ctx, in, turn)
	}
	later, epicErr := k.startEpic(ctx, t, in.Person) // an error must not hold up the reviews of the commits
	patient := activity.GetInfo(ctx).Attempt < patience
	open, did, err := k.planOpen(ctx, t, in, patient)
	if err == nil && !later { // later: the review of the epic is still to come
		err = k.noReview(ctx, t, in, did)
	}
	open, testErr := k.tested(ctx, t, in, turn, open, patient, did)
	if err == nil && testErr == nil && !did.waits { // the epic holds no tests; those of a pushed commit stay unknown until it is planned
		if serr := k.settleTests(ctx, in, turn); serr != nil {
			return later, serr
		}
	}
	for _, r := range open { // also with an error: these do not wait for the rest
		if lerr := k.Launch(ctx, r); lerr != nil {
			return later, fmt.Errorf("start the review of %s: %w", r.ShortSHA(), lerr)
		}
	}
	return later, planError(testErr, err, epicErr)
}

// planError joins them; a file of tests that cannot be used is no reason to try again.
func planError(tests error, others ...error) error {
	var app *temporal.ApplicationError
	if errors.As(tests, &app) {
		return tests
	}
	return errors.Join(append(others, tests)...)
}

// planOpen plans the hand-over, then the fixes that are still there: what was handed
// over meanwhile answers for them. did: see Planner.plan.
func (k *Worker) planOpen(ctx context.Context, t *taskmodel.Task, in *PlanInput, patient bool) (open []*Record, did *result, err error) {
	did = &result{}
	if !in.OnlyFixes {
		open, did, err = k.Planner.plan(ctx, t, in.Person, in.Head, patient)
	}
	if len(in.Fixes) == 0 {
		return open, did, err
	}
	fixes, ferr := k.Pushed.Still(ctx, t, in.Fixes)
	if ferr != nil {
		return open, did, errors.Join(err, ferr)
	}
	more, ferr := k.Planner.PlanFixes(ctx, t, in.Person, fixes)
	did.records = append(did.records, more...)
	return append(open, more...), did, errors.Join(err, ferr)
}

// epic starts the review that had to wait and reports whether it has to wait longer.
func (k *Worker) epic(ctx context.Context, in PlanInput) (bool, error) {
	ctx, t, err := k.planned(ctx, in)
	if err != nil || t == nil || taskmodel.IsClosed(t.Status) {
		return false, err
	}
	return k.startEpic(ctx, t, in.Person)
}

func (k *Worker) startEpic(ctx context.Context, t *taskmodel.Task, person string) (later bool, err error) {
	if k.Epics == nil {
		return false, nil
	}
	err = k.Epics.Start(ctx, t, person)
	var no *NotNow
	if errors.As(err, &no) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("start the review of the epic: %w", err)
	}
	return false, nil
}

// planned loads the task, nil when it was deleted.
func (k *Worker) planned(ctx context.Context, in PlanInput) (context.Context, *taskmodel.Task, error) {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return ctx, nil, temporal.NewNonRetryableApplicationError("bad review plan input", "BadInput", err)
	}
	ctx = asReviewer(ctx, in.TenantID)
	t, err := k.Effects.Tasks.Get(ctx, id)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return ctx, nil, nil
	}
	if err != nil {
		return ctx, nil, fmt.Errorf("load task: %w", err)
	}
	return ctx, t, nil
}
