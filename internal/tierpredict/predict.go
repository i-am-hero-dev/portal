package tierpredict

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
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Model is the Claude model of the prediction: one short structured answer.
const Model = "claude-haiku-5-5"

const (
	// attempts is how many times an invalid answer is put back to the model.
	attempts = 3
	// maxTokens leaves room for a model that thinks before it answers; the
	// answer itself is about 100 to 400 tokens.
	maxTokens = 2048
)

// Predictor runs one prediction. All of its steps can be run again after a
// crash: the run record decides what is left to do.
type Predictor struct {
	Tiers Tiers
	Tasks Tasks
	Store Store
	LLM   llm.Client
	Log   *zap.Logger
}

// Run predicts the tier of the task in.TaskID, or proposes a split. It
// returns an error only for a failure that may pass (database, model down),
// which Temporal retries; every other end is a state of the run.
func (p *Predictor) Run(ctx context.Context, in Input) error {
	ctx, t, run, err := p.load(ctx, in)
	if err != nil || t == nil {
		return err
	}
	if run.State == StateProposed && run.QuestionID == "" {
		return p.ask(ctx, t, run) // a crash left a proposal with no question
	}
	if run.State == StateApplying {
		return p.apply(ctx, t, run) // a crash left an answer that was not written
	}
	if run.State != StateRunning {
		return nil // finished, discarded or superseded: nothing to do
	}
	if why := Skip(t); why != "" {
		_, err = p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning}, StateSkipped, bson.D{{Key: "note", Value: why}})
		return err
	}
	active, err := p.Tiers.Active(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read tier set: %w", err)
	}
	if len(active.Set) == 0 {
		return p.drop(ctx, run, "no tier set is in force for this project")
	}
	ans, usage, err := p.ask3(ctx, t, active.Set)
	if err != nil {
		var perm *temporal.ApplicationError
		if errors.As(err, &perm) {
			return p.drop(ctx, run, "the model's answer stayed invalid: "+perm.Message())
		}
		return err
	}
	return p.finish(ctx, t, run, ans, usage)
}

// usageNote is the call's model and cost, appended to the history reason.
type usageNote struct {
	model         string
	inTok, outTok int64
}

func (u usageNote) String() string {
	return fmt.Sprintf("%s, %d in / %d out tokens", u.model, u.inTok, u.outTok)
}

// ask3 asks the model up to `attempts` times, putting each refusal back to it.
// An exhausted budget is a non-retryable error: asking the activity again
// would only spend the same calls on the same text.
func (p *Predictor) ask3(ctx context.Context, t *taskmodel.Task, set tasktier.Set) (*Answer, usageNote, error) {
	msgs := []llmmodel.Message{{Role: llmmodel.RoleUser, Content: Prompt(t, set)}}
	var used usageNote
	var last error
	for i := 0; i < attempts; i++ {
		resp, err := p.LLM.Complete(ctx, &llmmodel.CompletionRequest{
			AnthropicModel: Model, SystemPrompt: systemPrompt, Messages: msgs, MaxTokens: maxTokens,
		})
		if err != nil {
			return nil, used, fmt.Errorf("model: %w", err)
		}
		used.model, used.inTok, used.outTok = resp.Model, used.inTok+resp.Usage.InputTokens, used.outTok+resp.Usage.OutputTokens
		ans, perr := ParseAnswer(resp.Content, set)
		if perr == nil {
			return ans, used, nil
		}
		last = perr
		p.Log.Warn("tier prediction answer refused", zap.String("task", t.Key), zap.Int("attempt", i+1), zap.Error(perr))
		msgs = append(msgs, llmmodel.Message{Role: llmmodel.RoleAssistant, Content: resp.Content},
			llmmodel.Message{Role: llmmodel.RoleUser, Content: "That answer was refused: " + perr.Error() + ". Answer again with one valid JSON object."})
	}
	return nil, used, temporal.NewNonRetryableApplicationError(last.Error(), "InvalidAnswer", last)
}

// load puts the tenant and a system actor on ctx and loads the task and run.
// A nil task means nothing to do: the project has no confirmed repo.
func (p *Predictor) load(ctx context.Context, in Input) (context.Context, *taskmodel.Task, *Run, error) {
	if _, err := bson.ObjectIDFromHex(in.TaskID); err != nil || in.TenantID == "" || in.Gen == "" {
		return ctx, nil, nil, temporal.NewNonRetryableApplicationError("bad tier prediction input", "BadInput", err)
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "tier-predict", Type: actor.TypeSystem, Name: "tier-predict"})
	t, err := p.Tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("load task: %w", err)
	}
	applies, err := p.Tiers.Applies(ctx, t)
	if err != nil || !applies {
		return ctx, nil, nil, err
	}
	run, err := p.Store.Get(ctx, in.TaskID, in.Gen)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("load run: %w", err)
	}
	return ctx, t, run, nil
}

// drop ends the run with nothing recorded on the task, and logs why.
func (p *Predictor) drop(ctx context.Context, run *Run, why string) error {
	p.Log.Warn("tier prediction dropped", zap.String("task", run.TaskID), zap.String("why", why))
	_, err := p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateRunning}, StateDropped, bson.D{{Key: "note", Value: why}})
	return err
}

// Dropped is the workflow's last resort after the model could not be used:
// it ends the run so the task page does not wait for it for good.
func (p *Predictor) Dropped(ctx context.Context, in Input, why string) error {
	ctx = tenant.Set(ctx, in.TenantID)
	note := bson.D{{Key: "note", Value: clip(why, 300)}}
	if _, err := p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning, StateApplying}, StateDropped, note); err != nil {
		return err
	}
	// A proposal whose question could not be put to the owner would wait for
	// an answer nobody can give: end it visibly.
	run, err := p.Store.Get(ctx, in.TaskID, in.Gen)
	if err != nil || run.State != StateProposed || run.QuestionID != "" {
		return err
	}
	_, err = p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateProposed}, StateDropped, note)
	return err
}
