package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/mg"
)

// Pending is the outbox of tasks that changed in a way that may make their epic ready
// for a QA round. A request only marks a row here, so it neither waits for Temporal nor
// counts subtasks; the sweep of the waiter asks for each row and deletes it after
// Temporal took the signal. A row outlives a Temporal that is away, and no longer
// depends on the updatedAt of a task, which a delivery or a comment does not touch.
type Pending struct{ col *mongo.Collection }

// NewPending creates the outbox in "epic_qa_pending". Its _id is the task id, unique
// across tenants, so a task has one row however often it changes.
func NewPending(ses *mg.Session) *Pending { return &Pending{col: ses.Collection("epic_qa_pending")} }

// Mark records that the tasks of the tenant changed. Each mark gets a new id, so a drain
// that read an earlier mark never deletes a later one, also after the row was deleted
// and made again. An event that knows nobody (GitHub) keeps the person of an earlier
// mark: the round runs on the computer of who made the change.
func (p *Pending) Mark(ctx context.Context, tenantID string, ids []bson.ObjectID, person string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	writes := make([]mongo.WriteModel, 0, len(ids))
	for _, id := range ids {
		set := bson.D{{Key: "tenantID", Value: tenantID}, {Key: "mark", Value: bson.NewObjectID()}, {Key: "changedAt", Value: at}}
		update := bson.D{{Key: "$setOnInsert", Value: bson.D{{Key: "person", Value: person}}}}
		if person != "" {
			set, update = append(set, bson.E{Key: "person", Value: person}), nil
		}
		update = append(update, bson.E{Key: "$set", Value: set})
		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(bson.D{{Key: "_id", Value: id}}).SetUpsert(true).SetUpdate(update))
	}
	if _, err := p.col.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false)); err != nil {
		return fmt.Errorf("mark tasks for a QA look: %w", err)
	}
	return nil
}

// List returns at most limit rows of every tenant, the oldest change first. Only the
// waiter reads it, which serves all tenants.
func (p *Pending) List(ctx context.Context, limit int) ([]model.Pending, error) {
	cur, err := p.col.Find(ctx, bson.D{}, options.Find().SetSort(bson.D{{Key: "changedAt", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("list the tasks marked for a QA look: %w", err)
	}
	var out []model.Pending
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read the tasks marked for a QA look: %w", err)
	}
	return out, nil
}

// Done deletes the row when it was not marked again since it was read.
func (p *Pending) Done(ctx context.Context, r model.Pending) error {
	if _, err := p.col.DeleteOne(ctx, bson.D{{Key: "_id", Value: r.TaskID}, {Key: "mark", Value: r.Mark}}); err != nil {
		return fmt.Errorf("clear a task marked for a QA look: %w", err)
	}
	return nil
}

// Later moves a row that failed behind the others, so rows that keep failing do not
// fill every pass. The mark stays: it is still the same change.
func (p *Pending) Later(ctx context.Context, r model.Pending, at time.Time) error {
	_, err := p.col.UpdateOne(ctx, bson.D{{Key: "_id", Value: r.TaskID}, {Key: "mark", Value: r.Mark}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "changedAt", Value: at}}}})
	if err != nil {
		return fmt.Errorf("put back a task marked for a QA look: %w", err)
	}
	return nil
}

// EnsureIndexes: the drain reads the oldest change first.
func (p *Pending) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, p.col, []mongo.IndexModel{{Keys: bson.D{{Key: "changedAt", Value: 1}}}}); err != nil {
		return fmt.Errorf("ensure indexes of the QA outbox: %w", err)
	}
	return nil
}
