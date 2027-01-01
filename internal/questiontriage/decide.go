package questiontriage

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	llmmodel "iamhero.dev/internal/llm/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/llmprice"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	// maxTokens leaves room for a model that thinks before it answers; the
	// answer itself is about 100 tokens.
	maxTokens = 2048
	// rulesTimeout bounds the read of the project's rules file; without it a
	// slow GitHub would hold the question back.
	rulesTimeout = 20 * time.Second
)

// actorCtx puts the tenant and the triage as the actor on ctx.
func actorCtx(ctx context.Context, tenantID, taskID, qid string) (context.Context, error) {
	if _, err := bson.ObjectIDFromHex(taskID); err != nil || tenantID == "" || qid == "" {
		return ctx, temporal.NewNonRetryableApplicationError("bad question triage input", "BadInput", err)
	}
	return actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: "question-triage", Type: actor.TypeSystem, Name: "question triage"}), nil
}

// Decide asks the model about one question. It stores nothing: the result is
// kept by the workflow, so a retry of the write that follows costs no second
// call. Nil: the question is gone or already settled.
func (r *Triager) Decide(ctx context.Context, in One) (*taskmodel.QuestionTriage, error) {
	ctx, err := actorCtx(ctx, in.TenantID, in.TaskID, in.QuestionID)
	if err != nil {
		return nil, err
	}
	t, err := r.Tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return nil, fmt.Errorf("load task: %w", err)
	}
	q := pending(t, in.QuestionID)
	if q == nil {
		return nil, nil
	}
	others, err := r.Tasks.ListOpenQuestions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list open questions: %w", err)
	}
	cands := candidates(t, others)
	prompt := Prompt(t, q, r.projectRules(ctx, in.TenantID, t), cands)
	resp, full, err := r.ask(ctx, prompt)
	if err != nil {
		return nil, err
	}
	if full {
		return skipped("the daily limit of the sorting is used up"), nil
	}
	out, err := Parse(resp.Content, cands)
	if err != nil {
		return nil, fmt.Errorf("unusable answer: %w", err)
	}
	out.Model, out.At = resp.Model, utc.Now()
	logctx.L(ctx, r.Log).Info("question sorted", zap.String("task", t.Key), zap.String("question", q.ID), zap.String("decision", out.Decision))
	return out, nil
}

// ask reserves the most the call can cost, makes it, and returns the rest. A
// call that fails keeps its reservation: whether it was billed is not known.
func (r *Triager) ask(ctx context.Context, prompt string) (resp *llmmodel.CompletionResponse, full bool, err error) {
	day := utc.Now()
	// A token is at least one byte, so the byte count is never too low.
	most, ok := micros(Model, int64(len(systemPrompt)+len(prompt)+1000), maxTokens)
	if !ok {
		return nil, false, temporal.NewNonRetryableApplicationError("no price is known for "+Model, "NoPrice", nil)
	}
	room, err := r.Budget.Reserve(ctx, day, most)
	if err != nil {
		return nil, false, fmt.Errorf("reserve money: %w", err)
	}
	if !room {
		return nil, true, nil
	}
	resp, err = r.LLM.Complete(ctx, &llmmodel.CompletionRequest{
		AnthropicModel: Model, SystemPrompt: systemPrompt, MaxTokens: maxTokens,
		Messages: []llmmodel.Message{{Role: llmmodel.RoleUser, Content: prompt}},
	})
	if err != nil {
		return nil, false, fmt.Errorf("model: %w", err)
	}
	used, ok := micros(resp.Model, resp.Usage.InputTokens, resp.Usage.OutputTokens)
	if ok && used < most {
		if rerr := r.Budget.Return(ctx, day, most-used); rerr != nil {
			logctx.L(ctx, r.Log).Warn("question triage: unused money not returned to the day", zap.Error(rerr))
		}
	}
	return resp, false, nil
}

// micros is the price of a call in millionths of a dollar, rounded up.
func micros(model string, in, out int64) (int64, bool) {
	usd, ok := llmprice.Cost(model, false, llmprice.Tokens{In: in, Out: out})
	return int64(math.Ceil(usd * 1e6)), ok
}

// projectRules reads the project's rules file. No file, no GitHub App and a
// failed read all mean the general rules only.
func (r *Triager) projectRules(ctx context.Context, tenantID string, t *taskmodel.Task) string {
	if r.Rules == nil {
		return ""
	}
	rctx, cancel := context.WithTimeout(ctx, rulesTimeout)
	defer cancel()
	text, err := r.Rules.ProjectRules(rctx, tenantID, t.ProjectID)
	if err != nil {
		logctx.L(ctx, r.Log).Warn("question triage without the project's rules", zap.String("task", t.Key), zap.Error(err))
		return ""
	}
	return text
}

// Settle stores the decision and reports whether the question went back to the
// agent, also when an earlier attempt had already stored it.
func (r *Triager) Settle(ctx context.Context, in One, to *taskmodel.QuestionTriage) (bool, error) {
	ctx, err := actorCtx(ctx, in.TenantID, in.TaskID, in.QuestionID)
	if err != nil {
		return false, err
	}
	if to == nil {
		return false, temporal.NewNonRetryableApplicationError("no decision to store", "BadInput", errors.New("nil decision"))
	}
	q, err := r.Tasks.SettleTriage(ctx, in.TaskID, in.QuestionID, to)
	if err != nil {
		return false, fmt.Errorf("store the decision: %w", err)
	}
	return q.Returned(), nil
}

// Tell sends the reason to the session that asked.
func (r *Triager) Tell(ctx context.Context, in One) error {
	ctx, err := actorCtx(ctx, in.TenantID, in.TaskID, in.QuestionID)
	if err != nil {
		return err
	}
	return r.Tasks.TellReturned(ctx, in.TaskID, in.QuestionID)
}

// skipped sends a question to the owner without a decision.
func skipped(why string) *taskmodel.QuestionTriage {
	return &taskmodel.QuestionTriage{State: taskmodel.TriageOwner, Decision: taskmodel.TriageSkipped, Reason: why, At: utc.Now()}
}

func pending(t *taskmodel.Task, qid string) *taskmodel.Question {
	for i := range t.Questions {
		if q := &t.Questions[i]; q.ID == qid && q.InTriage() {
			return q
		}
	}
	return nil
}
