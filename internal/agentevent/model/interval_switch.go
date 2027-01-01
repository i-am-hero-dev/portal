package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// IntervalSwitch is one change of what a session works on.
type IntervalSwitch struct {
	// End is the open interval that ends at At; nil = there is none.
	End *Interval
	At  time.Time
	// Next is what the session goes on with from From; nil = nothing.
	Next *Binding
	From time.Time
}

// StartAfter is the From of an interval that covers only what comes after at:
// an interval reaches back by the slack. It may end before its From.
func StartAfter(at time.Time) time.Time { return at.Add(apart) }

// NewerClaim reports whether claim a was made after claim b, by their ids (see
// Binding.ID). Without an id it is from before the ids, so older.
func NewerClaim(a, b *bson.ObjectID) bool {
	return a != nil && (b == nil || a.Hex() > b.Hex())
}
