package contextreview

import (
	"context"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/logctx"
)

// Names on the waiter's worker.
const (
	WorkflowName   = "contextreview.review"
	reviewActivity = "contextreview.review_one"
)

// Workflow checks the context by meaning (when a model is set: embed, store,
// compare) and then, unless that already filed a similar context, asks the
// LLM. Retries are for crashes and a down database; the activities handle
// model failures themselves. An embedding that fails leaves the context
// unchecked and goes on to the LLM review.
func Workflow(ctx workflow.Context, in Input) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	if in.Model != "" {
		var texts MeaningTexts
		if err := workflow.ExecuteActivity(actx, meaningTextsActivity, in).Get(actx, &texts); err != nil {
			return fmt.Errorf("context texts %s: %w", in.Name, err)
		}
		if len(texts.Names) > 0 {
			vecs, err := embedtemporal.EmbedTexts(ctx, in.Model, texts.Texts)
			if err != nil {
				workflow.GetLogger(ctx).Warn("embed context, meaning check skipped", "error", err.Error())
			} else {
				var filed bool
				if err = workflow.ExecuteActivity(actx, meaningCheckActivity, MeaningInput{Input: in, Texts: texts, Vectors: vecs}).Get(actx, &filed); err != nil {
					return fmt.Errorf("meaning check %s: %w", in.Name, err)
				}
				if filed {
					return nil
				}
				if len(texts.Descs) > 0 {
					in.CheckedDescription = texts.Descs[0]
				}
			}
		}
	}
	if err := workflow.ExecuteActivity(actx, reviewActivity, in).Get(actx, nil); err != nil {
		return fmt.Errorf("review context %s: %w", in.Name, err)
	}
	return nil
}

// Register adds the workflow and its activity to the waiter's worker.
func Register(w worker.Worker, r *Reviewer) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(r.Review, activity.RegisterOptions{Name: reviewActivity})
	w.RegisterActivityWithOptions(r.Texts, activity.RegisterOptions{Name: meaningTextsActivity})
	w.RegisterActivityWithOptions(r.Check, activity.RegisterOptions{Name: meaningCheckActivity})
	w.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(r.Unchecked, activity.RegisterOptions{Name: sweepActivity})
	w.RegisterActivityWithOptions(r.UncheckedPage, activity.RegisterOptions{Name: sweepPageActivity})
}

// startTimeout bounds the start call, which runs off the request.
const startTimeout = 3 * time.Second

// Starter returns the hook the registry calls after a context was created
// or described. The start runs in its own goroutine, so the request never
// waits on Temporal; a failure to start only costs the proposal, so it is
// logged. One workflow id per context: a start while a check of an older
// description runs ends that one, so the newest description is the one
// checked.
// model is the embedding model of the meaning check, "" for none.
func Starter(c client.Client, taskQueue, model string, log *zap.Logger) func(ctx context.Context, tenantID, name string) {
	return func(ctx context.Context, tenantID, name string) {
		go func() {
			base := context.WithoutCancel(ctx)
			var err error
			// Three tries, 1 s then 4 s apart: a Temporal hiccup should not
			// leave the context on CHECKING for good.
			for try, wait := range []time.Duration{0, time.Second, 4 * time.Second} {
				time.Sleep(wait)
				sctx, cancel := context.WithTimeout(base, startTimeout)
				_, err = c.ExecuteWorkflow(sctx, client.StartWorkflowOptions{
					ID:                       "context-review-" + tenantID + "-" + name,
					TaskQueue:                taskQueue,
					WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
					WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_TERMINATE_EXISTING,
				}, WorkflowName, Input{TenantID: tenantID, Name: name, Model: model})
				cancel()
				if err == nil {
					return
				}
				logctx.L(base, log).Warn("start context review", zap.String("context", name), zap.Int("try", try+1), zap.Error(err))
			}
		}()
	}
}
