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
	"iamhero.dev/pkg/utc"
)

// Model is the Claude model of the prediction: one short structured answer.
const Model = "claude-haiku-5-5"

const (
	// attempts is how many times an invalid answer is put back to the model.
	attempts = 3
	// maxTokens caps the answer. A mixed answer lists a few parts and takes
	// 200 to 450 tokens; the cap stops a long one from adding seconds, and an
	// answer cut off is refused as invalid JSON and asked again.
	maxTokens = 900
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
	ctx = withTrace(ctx, t, in.Gen, in.Trigger)
	tlog(ctx, p.Log).Info("tier prediction: started",
		zap.Int64("start_delay_ms", utc.Now().Sub(run.StartedAt).Milliseconds()), zap.String("run_state", run.State), sinceCreate(ctx))
	defer p.logEnd(ctx, in)
	if run.State == StateApplying {
		return p.apply(ctx, t, run) // a crash left an answer that was not written
	}
	if run.State != StateRunning {
		return nil // finished, discarded or superseded: nothing to do
	}
	if why := Skip(t); why != "" {
		tlog(ctx, p.Log).Info("tier prediction: skipped", zap.String("why", why))
		_, err = p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning}, StateSkipped, bson.D{{Key: "note", Value: why}})
		return err
	}
	active, err := p.Tiers.Active(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read tier set: %w", err)
	}
	if active.Reading {
		return tasktier.ErrFileNotRead
	}
	tlog(ctx, p.Log).Info("tier prediction: set read", zap.String("set_source", string(active.Source)), zap.String("set_version", active.Version), zap.Int("tiers", len(active.Set)))
	if len(active.Set) == 0 {
		return p.drop(ctx, run, inputOf(t, active.Set), "no tier set is in force for this project", "no_tier_set")
	}
	ans, usage, err := p.ask3(ctx, t, active.Set)
	if err != nil {
		var perm *temporal.ApplicationError
		if errors.As(err, &perm) {
			return p.drop(ctx, run, inputOf(t, active.Set), "the model's answer stayed invalid: "+perm.Message(), "invalid_answer:"+refusalKind(err))
		}
		return err
	}
	if len(ans.Parts) > 0 {
		tlog(ctx, p.Log).Info("tier prediction: model answered mixed", zap.String("part_tiers", partNames(ans.Parts)), zap.Int("parts", len(ans.Parts)))
	} else {
		tlog(ctx, p.Log).Info("tier prediction: model answered", zap.String("tier", ans.Tier))
	}
	resolved := resolveMixed(ans, active.Set)
	if len(ans.Parts) > 0 {
		tlog(ctx, p.Log).Info("tier prediction: mixed resolved", zap.String("tier", resolved.Tier), zap.String("resolution", resolved.Resolution))
	}
	run.Input = inputOf(t, active.Set)
	return p.finish(ctx, t, run, resolved, usage)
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
		tlog(ctx, p.Log).Warn("tier prediction: answer refused", zap.Int("try", i+1), zap.String("refusal_kind", refusalKind(perr)))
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
	if err != nil {
		return ctx, nil, nil, err
	}
	if !applies { // the project lost its repo after the start: the run must not stay running
		_, err = p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning, StateApplying}, StateSkipped, bson.D{{Key: "note", Value: "the project has no repo in force"}})
		return ctx, nil, nil, err
	}
	run, err := p.Store.Get(ctx, in.TaskID, in.Gen)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("load run: %w", err)
	}
	return ctx, t, run, nil
}

// drop ends the run with nothing recorded on the task, and logs why.
// why goes on the run for the task page; only kind, a fixed word, goes to the log.
// The end is final for input: the same text and tiers would end the same way.
func (p *Predictor) drop(ctx context.Context, run *Run, input, why, kind string) error {
	tlog(ctx, p.Log).Warn("tier prediction: dropped", zap.String("why_kind", kind))
	_, err := p.Store.Move(ctx, run.TaskID, run.Gen, []string{StateRunning}, StateDropped,
		bson.D{{Key: "note", Value: why}, {Key: "input", Value: input}, {Key: "final", Value: true}})
	return err
}

// Dropped is the workflow's last resort after the model could not be used:
// it ends the run so the task page does not wait for it for good.
func (p *Predictor) Dropped(ctx context.Context, in Input, why string) error {
	ctx = tenant.Set(ctx, in.TenantID)
	note := bson.D{{Key: "note", Value: clip(why, 300)}}
	_, err := p.Store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning, StateApplying}, StateDropped, note)
	return err
}

// logEnd is the last line of a run: the state it ended in and the time since
// the task was created. A late finish is a warning so slow predictions can be
// found with one grep.
func (p *Predictor) logEnd(ctx context.Context, in Input) {
	state := "unknown"
	if run, err := p.Store.Get(ctx, in.TaskID, in.Gen); err == nil {
		state = run.State
	} else {
		tlog(ctx, p.Log).Debug("tier prediction: could not read the run for the final line", zap.Error(err))
	}
	lg := tlog(ctx, p.Log)
	fields := []zap.Field{zap.String("final_state", state), sinceCreate(ctx)}
	if elapsedSinceCreate(ctx) > slowTotal {
		lg.Warn("tier prediction: finished slowly", fields...)
		return
	}
	lg.Info("tier prediction: finished", fields...)
}
