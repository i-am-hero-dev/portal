package contextreview

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Model is the Claude model of the review: one short structured answer.
const Model = "claude-haiku-5-5"

// Input names the created context.
type Input struct {
	TenantID string `json:"tenantID"`
	Name     string `json:"name"`
	// Model is the embedding model of the meaning check; "" skips it.
	Model string `json:"model,omitempty"`
	// CheckedDescription identifies a revision whose meaning check completed
	// without a proposal. The fallback can finish only that description.
	CheckedDescription string `json:"checkedDescription,omitempty"`
}

// Reviewer is the activity: load the contexts, ask the model, file the
// proposal. It works on raw collections because the waiter has no session.
type Reviewer struct {
	Contexts Contexts   // contexts
	Thoughts Inbox      // the inbox
	LLM      llm.Client // nil: no LLM review, the meaning check only
	// Publisher announces the inbox items it adds (thought.created); nil in
	// tests that do not look at events.
	Publisher event.Publisher
	Log       *zap.Logger
	// beforeRecheck runs after the inbox item is filed and before the
	// description is checked again; tests redescribe there. nil in production.
	beforeRecheck func()
}

type ctxDoc struct {
	Name        string `bson:"name"`
	Description string `bson:"description"`
	ReviewedAt  any    `bson:"reviewedAt"`
}

// Review is idempotent: a context already reviewed is skipped, and the
// inbox item has an id derived from tenant and name, so a retry after a
// crash between the insert and the mark finds it already there.
func (r *Reviewer) Review(ctx context.Context, in Input) error {
	// An empty tenant must never reach a query (HERO-348): permanent, no retry.
	if in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	cur, err := r.Contexts.Find(ctx, bson.D{{Key: "tenantID", Value: in.TenantID}})
	if err != nil {
		return fmt.Errorf("list contexts: %w", err)
	}
	var docs []ctxDoc
	if err = cur.All(ctx, &docs); err != nil {
		return fmt.Errorf("decode contexts: %w", err)
	}
	var self *ctxDoc
	var others []Ctx
	for i := range docs {
		d := &docs[i]
		switch {
		case d.Name == in.Name:
			self = d
		case d.Description != "": // the model can judge only described ones
			others = append(others, Ctx{Name: d.Name, Description: d.Description})
		}
	}
	if self == nil || self.Description == "" || (in.CheckedDescription != "" && self.Description != in.CheckedDescription) {
		return nil
	}
	if r.LLM == nil || self.ReviewedAt != nil || len(others) == 0 {
		if in.Model == "" || in.CheckedDescription != "" {
			return r.finish(ctx, in, self.Description)
		}
		return nil
	}
	v, err := r.ask(ctx, Ctx{Name: self.Name, Description: self.Description}, others)
	if err != nil {
		logctx.L(ctx, r.Log).Warn("review context with model", zap.String("context", in.Name), zap.Error(err))
		// The fallback is best-effort. Keep an incomplete meaning check
		// pending, but do not ask the fallback model again for this text.
		return r.mark(ctx, in, self.Description, Verdict{})
	}
	if v.Merge {
		if err = r.propose(ctx, in, v); err != nil {
			return err
		}
	}
	return r.mark(ctx, in, self.Description, v)
}

func (r *Reviewer) ask(ctx context.Context, self Ctx, others []Ctx) (Verdict, error) {
	prompt, err := Prompt(self, others)
	if err != nil {
		return Verdict{}, err
	}
	resp, err := r.LLM.Complete(ctx, &llmmodel.CompletionRequest{
		AnthropicModel: Model,
		SystemPrompt:   systemPrompt,
		Messages:       []llmmodel.Message{{Role: llmmodel.RoleUser, Content: prompt}},
		MaxTokens:      1024,
	})
	if err != nil {
		return Verdict{}, fmt.Errorf("model: %w", err)
	}
	return Parse(resp.Content, self.Name, others)
}

// propose adds the inbox item; a duplicate id means a retry already did.
func (r *Reviewer) propose(ctx context.Context, in Input, v Verdict) error {
	now := utc.Now()
	t := &thoughtmodel.Thought{
		ID: ProposalID(in), TenantID: in.TenantID, Content: InboxText(in.Name, v),
		Status: thoughtmodel.StatusRaw, Source: thoughtmodel.SourceAPI, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.Thoughts.InsertOne(ctx, t)
	if err == nil {
		r.announce(ctx, t)
	}
	if err != nil && !mongo.IsDuplicateKeyError(err) {
		return fmt.Errorf("add merge proposal: %w", err)
	}
	return nil
}

func (r *Reviewer) mark(ctx context.Context, in Input, description string, v Verdict) error {
	set := bson.D{{Key: "reviewedAt", Value: utc.Now()}, {Key: "reviewMerge", Value: v.Into}}
	if in.Model == "" || in.CheckedDescription != "" {
		set = append(set, bson.E{Key: "unchecked", Value: false})
	}
	_, err := r.Contexts.UpdateOne(ctx, descriptionFilter(in, description), bson.D{{Key: "$set", Value: set}})
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("mark context reviewed: %w", err)
	}
	return nil
}

// ProposalID is the inbox item id of the proposal for one context: the
// first 12 bytes of a hash, so the same proposal is never filed twice.
func ProposalID(in Input) bson.ObjectID {
	sum := sha256.Sum256([]byte("context-review\x00" + in.TenantID + "\x00" + in.Name))
	var id bson.ObjectID
	copy(id[:], sum[:12])
	return id
}

func descriptionFilter(in Input, description string) bson.D {
	return bson.D{{Key: "tenantID", Value: in.TenantID}, {Key: "name", Value: in.Name}, {Key: "description", Value: description}}
}

func (r *Reviewer) finish(ctx context.Context, in Input, description string) error {
	_, err := r.Contexts.UpdateOne(ctx, descriptionFilter(in, description),
		bson.D{{Key: "$set", Value: bson.D{{Key: "unchecked", Value: false}}}})
	if err != nil {
		return fmt.Errorf("finish context review: %w", err)
	}
	return nil
}
