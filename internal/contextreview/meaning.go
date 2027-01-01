package contextreview

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/contexts"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/utc"
)

// The check by meaning: create_context only compares words (it must answer
// at once), so after a context is described the workflow embeds it and the
// contexts that have no vector of the model yet, stores the vectors, and
// compares by cosine. A similar context is put in the owner's inbox with
// the merge_contexts call; nothing is merged or refused by it.

// Activity names.
const (
	meaningTextsActivity = "contextreview.meaning_texts"
	meaningCheckActivity = "contextreview.meaning_check"
)

// MeaningTexts lists what to embed: the context itself first, then every
// described context without a vector of the model.
type MeaningTexts struct {
	Names []string `json:"names"`
	Texts []string `json:"texts"`
	// Descs are the descriptions the texts were made from: a vector is
	// stored only while the context still has that description.
	Descs []string `json:"descs"`
}

// MeaningInput is the check's argument: the texts and their vectors.
type MeaningInput struct {
	Input
	Texts   MeaningTexts `json:"texts"`
	Vectors [][]float32  `json:"vectors"`
}

type meaningDoc struct {
	Name        string    `bson:"name"`
	Description string    `bson:"description"`
	Model       string    `bson:"model"`
	Vector      []float32 `bson:"vector"`
}

// Texts is the first activity. An empty result means nothing to check (the
// context was deleted or has no description).
func (r *Reviewer) Texts(ctx context.Context, in Input) (MeaningTexts, error) {
	if in.TenantID == "" {
		return MeaningTexts{}, temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	all, err := r.load(ctx, in.TenantID)
	if err != nil {
		return MeaningTexts{}, err
	}
	var out MeaningTexts
	for i := range all {
		d := &all[i]
		if d.Name == in.Name && d.Description != "" {
			out.Names = append([]string{d.Name}, out.Names...)
			out.Texts = append([]string{contexts.EmbedText(d.Name, d.Description)}, out.Texts...)
			out.Descs = append([]string{d.Description}, out.Descs...)
		}
	}
	if len(out.Names) == 0 {
		return MeaningTexts{}, nil
	}
	for i := range all {
		d := &all[i]
		if d.Name != in.Name && d.Description != "" && (d.Model != in.Model || len(d.Vector) == 0) {
			out.Names = append(out.Names, d.Name)
			out.Texts = append(out.Texts, contexts.EmbedText(d.Name, d.Description))
			out.Descs = append(out.Descs, d.Description)
		}
	}
	return out, nil
}

// Check is the second activity: store the vectors and file an inbox item when a
// context means the same. Only a completed review clears unchecked. It
// returns true when it filed one (the LLM review is then not needed).
//
//nolint:gocritic // a Temporal activity takes its input by value
func (r *Reviewer) Check(ctx context.Context, in MeaningInput) (bool, error) {
	if in.TenantID == "" || len(in.Vectors) != len(in.Texts.Names) || len(in.Vectors) == 0 || len(in.Texts.Descs) != len(in.Texts.Names) {
		return false, temporal.NewNonRetryableApplicationError("bad meaning input", "BadInput", nil)
	}
	for i, name := range in.Texts.Names {
		set := bson.D{{Key: "model", Value: in.Model}, {Key: "vector", Value: in.Vectors[i]}}
		// Only while the text is the one embedded: a redescribe meanwhile
		// starts its own check.
		filter := bson.D{{Key: "tenantID", Value: in.TenantID}, {Key: "name", Value: name}, {Key: "description", Value: in.Texts.Descs[i]}}
		res, err := r.Contexts.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}})
		if err != nil {
			return false, fmt.Errorf("store context vector: %w", err)
		}
		if i == 0 && res.MatchedCount == 0 {
			// The context was redescribed (or deleted) since: this check is
			// stale, the newer one decides. Nothing is filed.
			return false, nil
		}
	}
	all, err := r.load(ctx, in.TenantID)
	if err != nil {
		return false, err
	}
	list := make([]contexts.Context, 0, len(all))
	for i := range all {
		if all[i].Model == in.Model {
			list = append(list, contexts.Context{Name: all[i].Name, Description: all[i].Description, Vector: all[i].Vector})
		}
	}
	near := contexts.MeaningDuplicates(list, in.Vectors[0], in.Name)
	if len(near) == 0 {
		return false, nil
	}
	v := Verdict{Merge: true, Into: near[0].Name, Reason: "similar meaning by embedding: " + contexts.Format(near, 3)}
	if err := r.fileMeaning(ctx, &in, v); err != nil {
		return false, err
	}
	return true, r.finish(ctx, in.Input, in.Texts.Descs[0])
}

// fileMeaning adds the inbox item. Its id is derived from tenant, name and
// the embedded text, so a retry never files it twice while a redescribe
// that is still similar files a new one.
func (r *Reviewer) fileMeaning(ctx context.Context, in *MeaningInput, v Verdict) error {
	sum := sha256.Sum256([]byte("context-meaning\x00" + in.TenantID + "\x00" + in.Name + "\x00" + in.Texts.Texts[0]))
	var id bson.ObjectID
	copy(id[:], sum[:12])
	now := utc.Now()
	t := &thoughtmodel.Thought{
		ID: id, TenantID: in.TenantID, Content: InboxText(in.Name, v),
		Status: thoughtmodel.StatusRaw, Source: thoughtmodel.SourceAPI, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.Thoughts.InsertOne(ctx, t)
	if mongo.IsDuplicateKeyError(err) {
		// An earlier try filed it while the description still matched:
		// that item stands, this try takes nothing back.
		return nil
	}
	if err != nil {
		return fmt.Errorf("add similar-context item: %w", err)
	}
	// Filed, then checked: if the description changed before this point the
	// item is taken back (the newer check decides). A redescribe after this
	// point leaves an item about the description the owner had when it was
	// filed, which the next check of the new description does not hide.
	if r.beforeRecheck != nil {
		r.beforeRecheck()
	}
	n, err := r.Contexts.CountDocuments(ctx, bson.D{{Key: "tenantID", Value: in.TenantID}, {Key: "name", Value: in.Name},
		{Key: "description", Value: in.Texts.Descs[0]}})
	if err != nil {
		return fmt.Errorf("re-check context description: %w", err)
	}
	if n == 0 {
		// Only this try's own item, and only while the owner has not
		// touched it yet.
		if _, err = r.Thoughts.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "status", Value: thoughtmodel.StatusRaw}}); err != nil {
			return fmt.Errorf("take back stale similar-context item: %w", err)
		}
		return nil
	}
	r.announce(ctx, t)
	return nil
}

func (r *Reviewer) load(ctx context.Context, tenantID string) ([]meaningDoc, error) {
	cur, err := r.Contexts.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}})
	if err != nil {
		return nil, fmt.Errorf("list contexts: %w", err)
	}
	var out []meaningDoc
	if err = cur.All(ctx, &out); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("decode contexts: %w", err)
	}
	return out, nil
}
