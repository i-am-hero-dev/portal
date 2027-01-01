// Package storage — revision.go counts the writes of a task, so a save can tell
// that the task is not the one it read.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// nextRev goes into every update that writes a field of taskSetDoc (its search
// words are made of the tags too): without it a save in flight puts the old value
// back. It also goes with what a save decides by, the questions, scenarios and
// the stale mark: without it a task could close while a question is being asked.
func nextRev() bson.E {
	return bson.E{Key: opInc, Value: bson.D{{Key: model.FieldRev, Value: 1}}}
}

// updateFilter finds the task to write, only while nobody has written it since it was
// read: a save writes the whole task, so an older copy would undo a newer move.
func updateFilter(t *model.Task) bson.D {
	filter := bson.D{{Key: "_id", Value: t.ID}, {Key: "deletedAt", Value: nil}, atRev(readRev(t))}
	switch g := t.PendingClaim; {
	case g == nil:
	case g.Held == nil:
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: claimField, Value: nil}},
			bson.D{{Key: "claim.expiresAt", Value: bson.D{{Key: opLte, Value: g.At}}}},
		}})
	default:
		filter = append(filter, bson.E{Key: fieldClaimActor, Value: g.Held.ActorID},
			bson.E{Key: fieldClaimedAt, Value: g.Held.ClaimedAt},
			bson.E{Key: "claim.expiresAt", Value: bson.D{{Key: "$gt", Value: g.At}}})
	}
	return filter
}

// readRev is the revision that the copy was read at.
func readRev(t *model.Task) int64 {
	if t.PendingRev != nil {
		return *t.PendingRev
	}
	return t.Rev
}

// atRev matches a task that nobody has written since it had this revision.
func atRev(rev int64) bson.E {
	if rev == 0 { // a task from before the counter has no field
		return bson.E{Key: model.FieldRev, Value: bson.D{{Key: "$in", Value: bson.A{nil, 0}}}}
	}
	return bson.E{Key: model.FieldRev, Value: rev}
}

// notUpdated is the error of an update that matched nothing. A guarded one may also have
// lost its task, which reading it again tells; for another one it is looked up here.
func (s *MongoStorage) notUpdated(ctx context.Context, t *model.Task) error {
	if t.PendingRev != nil {
		return task.ErrTaskChanged
	}
	n, err := s.coll.CountDocuments(ctx, scoped(ctx, bson.D{{Key: "_id", Value: t.ID}, {Key: "deletedAt", Value: nil}}))
	if err != nil {
		return fmt.Errorf("look for the task that was not updated: %w", err)
	}
	if n > 0 {
		return task.ErrTaskChanged
	}
	return task.ErrTaskNotFound
}

// Revisions raises the revision of a task for a fact that is stored elsewhere and that
// writes of the task are decided by: a write that was decided before it is refused.
type Revisions struct{ coll *mongo.Collection }

// NewRevisions creates it.
func NewRevisions(ses *mg.Session) *Revisions {
	return &Revisions{coll: ses.Collection("tasks")}
}

// Raise adds one. A task that is gone has no writes to refuse.
func (r *Revisions) Raise(ctx context.Context, tenantID string, taskID bson.ObjectID) error {
	if _, err := r.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "tenantID", Value: tenantID}}, bson.D{nextRev()}); err != nil {
		return fmt.Errorf("raise the revision of a task: %w", err)
	}
	return nil
}
