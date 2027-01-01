package questiontriage

import (
	"errors"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
)

// Triage sorts the questions of one ask_owner call side by side: one that
// fails or is slow does not hold the others back.
func Triage(ctx workflow.Context, in Input) error {
	wg := workflow.NewWaitGroup(ctx)
	errs := make([]error, len(in.QuestionIDs))
	for i, qid := range in.QuestionIDs {
		wg.Add(1)
		workflow.Go(ctx, func(ctx workflow.Context) {
			defer wg.Done()
			errs[i] = triageOne(ctx, One{TenantID: in.TenantID, TaskID: in.TaskID, QuestionID: qid})
		})
	}
	wg.Wait(ctx)
	return errors.Join(errs...)
}

// triageOne decides, stores and tells. When no decision can be had in time the
// question goes to the owner. If even storing fails, the sweep does it later.
func triageOne(ctx workflow.Context, q One) error {
	decide := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    90 * time.Second,
		ScheduleToCloseTimeout: 4 * time.Minute,
		RetryPolicy:            &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 5 * time.Second},
	})
	var to *taskmodel.QuestionTriage
	if err := workflow.ExecuteActivity(decide, DecideActivity, q).Get(decide, &to); err != nil {
		workflow.GetLogger(ctx).Warn("question not sorted, it goes to the owner", "question", q.QuestionID, "error", err.Error())
		to = &taskmodel.QuestionTriage{
			State: taskmodel.TriageOwner, Decision: taskmodel.TriageSkipped,
			Reason: "the sorting failed: " + clip(cause(err), 200), At: workflow.Now(ctx),
		}
	}
	if to == nil {
		return nil // settled or gone meanwhile
	}
	store := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 2 * time.Second, BackoffCoefficient: 2},
	})
	var returned bool
	if err := workflow.ExecuteActivity(store, SettleActivity, q, to).Get(store, &returned); err != nil {
		return err
	}
	if !returned {
		return nil
	}
	return workflow.ExecuteActivity(store, TellActivity, q).Get(store, nil)
}

// cause is the message of the failure without Temporal's wrapping.
func cause(err error) string {
	var app *temporal.ApplicationError
	var late *temporal.TimeoutError
	switch {
	case errors.As(err, &app):
		return app.Message()
	case errors.As(err, &late):
		return "it took too long"
	}
	return err.Error()
}

// Register registers the triage on the waiter.
func Register(w worker.Worker, t *Triager) {
	w.RegisterWorkflowWithOptions(Triage, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(t.Decide, activity.RegisterOptions{Name: DecideActivity})
	w.RegisterActivityWithOptions(t.Settle, activity.RegisterOptions{Name: SettleActivity})
	w.RegisterActivityWithOptions(t.Tell, activity.RegisterOptions{Name: TellActivity})
}
