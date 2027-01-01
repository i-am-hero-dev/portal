package model

import (
	"crypto/sha256"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PastField is the stored name of CommitReview.Past.
const PastField = "reviewCommit.past"

// PastPoints says how many findings of earlier reviews on the files of its change there
// were for a review, and how many its prompt has. Half of the tasks get none, so that the
// rounds of both halves can be compared where Found is not 0. Failed: the hub did not
// answer the runner, so nobody knows how many there were.
type PastPoints struct {
	Found  int  `bson:"found" json:"found"`
	Given  int  `bson:"given" json:"given"`
	Failed bool `bson:"failed,omitempty" json:"failed,omitempty"`
}

// Valid reports whether a runner can have counted so.
func (p *PastPoints) Valid() bool {
	return p.Given >= 0 && p.Given <= p.Found && !(p.Failed && p.Found > 0)
}

// GetsPast reports whether the reviewers of the task get such findings: the same in every
// round, and as good as by chance between tasks.
func GetsPast(taskID bson.ObjectID) bool {
	return sha256.Sum256(taskID[:])[0]&1 == 0
}
