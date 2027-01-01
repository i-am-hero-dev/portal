package storage

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// withTierMark adds a staged pending actual tier (and its history entry) to
// an Update, so the move to review and the mark are one write: both happen or
// neither does. No staged mark: unchanged. The fields join the update's
// existing "$set" and "$push" (the link log's) because an update document may
// hold each operator only once.
func withTierMark(update bson.D, st *tasktier.Staged) bson.D {
	if st == nil {
		return update
	}
	update = addToOperator(update, "$set", bson.E{Key: "tier.actual", Value: st.Actual})
	return addToOperator(update, opPush, bson.E{Key: "tier.history", Value: bson.D{{Key: opEach, Value: bson.A{st.Change}}}})
}

// addToOperator puts field into the operator's document of update, creating
// the operator when the update has none.
func addToOperator(update bson.D, op string, field bson.E) bson.D {
	for i, e := range update {
		if e.Key == op {
			update[i].Value = append(e.Value.(bson.D), field)
			return update
		}
	}
	return append(update, bson.E{Key: op, Value: bson.D{field}})
}
