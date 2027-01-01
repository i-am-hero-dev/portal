package taskreview

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Reviewer runs one review. Every step can run again after a crash: the
// review stored on the task decides what is left to do.
type Reviewer struct {
	Tasks    Tasks
	Comments Comments
	Projects Projects
	Store    Store
	Budget   Budget
	LLM      llm.Client
	Log      *zap.Logger
}

// Run judges the task of in against its project's PRD and applies the verdict.
// It returns an error only for a failure that may pass (database, model down),
// which Temporal retries; every other end is a state of the review.
func (r *Reviewer) Run(ctx context.Context, in Input) error {
	ctx, t, err := r.load(ctx, in)
	if err != nil || t == nil {
		return err
	}
	rev := t.PRDReview
	if rev.State != taskmodel.PRDReviewPending {
		return r.finish(ctx, t) // a verdict is stored: finish what it asks for
	}
	proj, err := r.Projects.FindByID(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	if proj.PRD == "" {
		return r.letThrough(ctx, t, "the project has no PRD to review against")
	}
	// The slot is taken only now: a task let through for having no PRD costs none.
	holder := ReviewHolder(in.TaskID, in.Gen)
	ok, err := r.Budget.Reserve(ctx, utc.Now(), DailyLimit, holder)
	if err != nil {
		return fmt.Errorf("reserve a review slot: %w", err)
	}
	if !ok {
		return r.letThrough(ctx, t, "the daily limit of reviews is used up")
	}
	v, err := r.ask(ctx, t, Prompt(proj, t))
	if err != nil {
		r.giveBack(ctx, holder, err)
		return err
	}
	won, err := r.Store.SettlePRDReview(ctx, t.ID, in.Gen, &taskmodel.PRDReview{
		State: v.State, Reason: v.Reason, At: utc.Now(), PRDAt: proj.PRDUpdatedAt, OwnerAsked: rev.OwnerAsked, RewriteTitle: v.Title, RewriteDescription: v.Description,
		OriginalTitle: originalOf(v, t.Title), OriginalDescription: originalOf(v, t.Description),
	})
	if err != nil || !won {
		return err // lost: the owner reversed it or a newer review runs
	}
	t.PRDReview = &taskmodel.PRDReview{State: v.State, Gen: in.Gen, Reason: v.Reason, RewriteTitle: v.Title, RewriteDescription: v.Description}
	return r.finish(ctx, t)
}

// giveBack returns the reserved slot when the model could not be reached: a
// provider outage that Temporal retries must not use up the day's allowance on
// calls that never produced an answer. An answer that came back and was refused
// (InvalidAnswer) was a real call and keeps its slot.
func (r *Reviewer) giveBack(ctx context.Context, holder string, cause error) {
	var app *temporal.ApplicationError
	if errors.As(cause, &app) && app.Type() == "InvalidAnswer" {
		return
	}
	if err := r.Budget.Release(ctx, utc.Now(), holder); err != nil {
		logctx.L(ctx, r.Log).Warn("give back a review slot failed", zap.Error(err))
	}
}

// ask asks the model up to `attempts` times, putting each refusal back to it.
// An exhausted budget is a non-retryable error: asking the activity again
// would spend the same calls on the same text.
func (r *Reviewer) ask(ctx context.Context, t *taskmodel.Task, prompt string) (*Verdict, error) {
	msgs := []llmmodel.Message{{Role: llmmodel.RoleUser, Content: prompt}}
	var last error
	for i := 0; i < attempts; i++ {
		resp, err := r.LLM.Complete(ctx, &llmmodel.CompletionRequest{
			AnthropicModel: Model, SystemPrompt: systemPrompt, Messages: msgs, MaxTokens: maxTokens,
		})
		if err != nil {
			return nil, fmt.Errorf("model: %w", err)
		}
		v, perr := ParseVerdict(resp.Content)
		if perr == nil {
			return v, nil
		}
		last = perr
		logctx.L(ctx, r.Log).Warn("task review answer refused", zap.String("task", t.Key), zap.Int("attempt", i+1), zap.Error(perr))
		msgs = append(msgs, llmmodel.Message{Role: llmmodel.RoleAssistant, Content: resp.Content},
			llmmodel.Message{Role: llmmodel.RoleUser, Content: "That answer was refused: " + perr.Error() + ". Answer again with one valid JSON object."})
	}
	return nil, temporal.NewNonRetryableApplicationError(last.Error(), "InvalidAnswer", last)
}

// load puts the tenant and a system actor on ctx and loads the task. A nil
// task means there is nothing to do: the task is gone or this run is not the
// one on the task (the owner reversed the review, or a newer run replaced it).
func (r *Reviewer) load(ctx context.Context, in Input) (context.Context, *taskmodel.Task, error) {
	if _, err := bson.ObjectIDFromHex(in.TaskID); err != nil || in.TenantID == "" || in.Gen == "" {
		return ctx, nil, temporal.NewNonRetryableApplicationError("bad task review input", "BadInput", err)
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "task-review", Type: actor.TypeSystem, Name: "task review"})
	t, err := r.Tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return ctx, nil, fmt.Errorf("load task: %w", err)
	}
	if t.PRDReview == nil || t.PRDReview.Gen != in.Gen || t.PRDReview.Applied {
		return ctx, nil, nil
	}
	return ctx, t, nil
}

// Unavailable is the workflow's last resort when the model could not be used:
// it lets the task through, visibly, so nothing waits on the review for good.
func (r *Reviewer) Unavailable(ctx context.Context, in Input, why string) error {
	ctx, t, err := r.load(ctx, in)
	if err != nil || t == nil {
		return err
	}
	if t.PRDReview.State != taskmodel.PRDReviewPending {
		return nil
	}
	return r.letThrough(ctx, t, "the review could not run ("+clip(why, 200)+")")
}

// letThrough ends the review with no verdict: the task is not locked any more
// and says so.
func (r *Reviewer) letThrough(ctx context.Context, t *taskmodel.Task, why string) error {
	won, err := r.Store.SettlePRDReview(ctx, t.ID, t.PRDReview.Gen, &taskmodel.PRDReview{
		State: taskmodel.PRDReviewUnavailable, Reason: why, At: utc.Now(), OwnerAsked: t.PRDReview.OwnerAsked,
	})
	if err != nil || !won {
		return err
	}
	logctx.L(ctx, r.Log).Warn("task review let the task through", zap.String("task", t.Key), zap.String("why", why))
	t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewUnavailable, Gen: t.PRDReview.Gen, Reason: why}
	return r.finish(ctx, t)
}

// originalOf is the text to keep for the owner: only a "partly" verdict
// rewrites anything, so only it keeps the original.
func originalOf(v *Verdict, text string) string {
	if v.State != taskmodel.PRDReviewPartly {
		return ""
	}
	return text
}
