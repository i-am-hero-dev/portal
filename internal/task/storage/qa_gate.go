package storage

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// withQAGate adds to the stored QA sets, which no save replaces. What is new goes only with
// a save on a revision: an older copy must not mark or confirm a round.
func withQAGate(update bson.D, t *model.Task) bson.D {
	add := bson.D{}
	if t.PendingQAMark != nil && t.PendingRev != nil {
		add = append(add, bson.E{Key: "qaMarks", Value: *t.PendingQAMark})
	}
	if len(t.PendingQAConfirmed) > 0 && t.PendingRev != nil && t.Status == model.StatusDone {
		add = append(add, bson.E{Key: "qaConfirmed", Value: bson.D{{Key: "$each", Value: t.PendingQAConfirmed}}})
	}
	if len(add) == 0 {
		return update
	}
	return append(update, bson.E{Key: "$addToSet", Value: add})
}
