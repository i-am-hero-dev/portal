package inboxtriage

import (
	"context"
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

	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// Like the embedding sweep (HERO-104), the triage is proactive: a Temporal
// Schedule runs Sweep every minute in the waiter; it lists inbox items with
// no suggestion and triages them one by one. Capture paths (web, API, MCP,
// webhooks) need no change and no request waits for the model.
const (
	SweepWorkflowName = "inboxtriage.sweep" //nolint:gosec // G101: a workflow name, not a credential
	pendingActivity   = "inboxtriage.pending"
	triageActivity    = "inboxtriage.triage_one"
	scheduleID        = "inboxtriage-sweep"
	sweepEvery        = time.Minute
	// Model is the Claude model of the triage: one short structured answer.
	Model = "claude-haiku-5-5"
)

// Sweep triages the pending items in order. One item failing does not stop
// the others: its error is stored on it and it is tried again later.
func Sweep(ctx workflow.Context) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	var items []Item
	if err := workflow.ExecuteActivity(actx, pendingActivity).Get(actx, &items); err != nil {
		return fmt.Errorf("list pending inbox items: %w", err)
	}
	tctx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		// The activity stores a failure itself; a retry is only for a crash.
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	log := workflow.GetLogger(ctx)
	for _, it := range items {
		if err := workflow.ExecuteActivity(tctx, triageActivity, it).Get(tctx, nil); err != nil {
			log.Warn("inbox triage failed", "error", err.Error())
		}
	}
	return nil
}

// Triager does one item: context, one model call, the checked answer
// stored. It is idempotent: a second run replaces the suggestion.
type Triager struct {
	Store *Store
	LLM   llm.Client
}

// One triages one item. A model or parse failure is stored on the item as
// its error (the page then shows nothing) and is not an activity error.
func (t *Triager) One(ctx context.Context, it Item) error {
	// An empty tenant must never reach a query (HERO-348): permanent, no retry.
	if it.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	c, err := t.Store.Context(ctx, it.TenantID, it.Content)
	if err != nil {
		return err // a database problem: let Temporal retry
	}
	tr, why := t.suggest(ctx, it.Content, c)
	if why != "" {
		tr = &thoughtmodel.Triage{Error: why}
	}
	return t.Store.Save(ctx, it.TenantID, it.ID, tr)
}

func (t *Triager) suggest(ctx context.Context, item string, c *Context) (tr *thoughtmodel.Triage, why string) {
	prompt, err := Prompt(item, c)
	if err != nil {
		return nil, err.Error()
	}
	resp, err := t.LLM.Complete(ctx, &llmmodel.CompletionRequest{
		AnthropicModel: Model,
		SystemPrompt:   systemPrompt,
		Messages:       []llmmodel.Message{{Role: llmmodel.RoleUser, Content: prompt}},
		// Room for a model that thinks before it answers; the answer itself
		// is about 100 tokens.
		MaxTokens: 2048,
	})
	if err != nil {
		return nil, "model: " + cut(err.Error(), 300)
	}
	tr, err = Parse(resp.Content, c)
	if err != nil {
		// The start of the reply, to see on the item why it failed.
		return nil, "answer: " + err.Error() + ": " + oneLine(cut(resp.Content, 200))
	}
	return tr, ""
}

// Register registers the sweep and its activities on the waiter's worker.
func Register(w worker.Worker, t *Triager) {
	w.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(t.Store.Pending, activity.RegisterOptions{Name: pendingActivity})
	w.RegisterActivityWithOptions(t.One, activity.RegisterOptions{Name: triageActivity})
}

// EnsureSchedule creates the every-minute schedule once; overlapping runs
// are skipped.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "inboxtriage-sweep-run",
			Workflow:                 SweepWorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 10 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create inbox triage schedule: %w", err)
	}
	return nil
}
