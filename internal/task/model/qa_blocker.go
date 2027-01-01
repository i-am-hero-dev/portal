package model

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// QABlocker is a finding of a QA round that keeps its epic from being done. The number of
// the round and the key are its identity: one key can block from two rounds.
type QABlocker struct {
	Round int
	Key   string
	// RoundID is what a confirmed close is marked with; it is no part of the identity.
	RoundID bson.ObjectID
}

// AllShown reports whether a person has seen each of the blockers, by round number and key.
func AllShown(blockers, shown []QABlocker) bool {
	return !slices.ContainsFunc(blockers, func(b QABlocker) bool {
		return !slices.ContainsFunc(shown, func(s QABlocker) bool { return s.Round == b.Round && s.Key == b.Key })
	})
}
