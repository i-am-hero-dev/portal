package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ReadResult is how the reading by a model ended in a scan.
type ReadResult struct {
	Commits int `bson:"commits"`
	Found   int `bson:"found"`
	// USD is what the answers cost; Unpriced: one of them has no known price.
	USD      float64   `bson:"usd"`
	Unpriced bool      `bson:"unpriced,omitempty"`
	Problems []Problem `bson:"problems,omitempty"`
}

// Read is what models were asked about one commit.
type Read struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	TenantID  string        `bson:"tenantID"`
	Repo      string        `bson:"repo"`
	SHA       string        `bson:"sha"`
	// DoneAt is when it was read in full; nil = not yet.
	DoneAt *time.Time `bson:"doneAt,omitempty"`
	// Parts are the ids of the parts that were read.
	Parts []string `bson:"parts,omitempty"`
	// Findings are the points of these parts, stored with them and so before the list of
	// the findings has them.
	Findings []Finding `bson:"findings,omitempty"`
	// Bad has one entry for each useless answer: the part and the model, see BadKey.
	Bad   []string `bson:"bad,omitempty"`
	Calls []Call   `bson:"calls,omitempty"`
}

// BadKey names a question that a model gave no valid answer to.
func BadKey(part, model string) string { return part + " " + model }

// Tries counts the useless answers of a model about a part.
func (r *Read) Tries(part, model string) int {
	n, key := 0, BadKey(part, model)
	for _, b := range r.Bad {
		if b == key {
			n++
		}
	}
	return n
}

// FoundSince counts what was found since a moment, such as the start of a scan.
func (r *Read) FoundSince(at time.Time) int {
	n := 0
	for i := range r.Findings {
		if !r.Findings[i].FoundAt.Before(at) {
			n++
		}
	}
	return n
}

// Answer is what one answer of a model says about a part.
type Answer struct {
	Call Call
	// Part is empty when the answer is not valid.
	Part     string
	Findings []Finding
	// Bad is set when it is not valid, see BadKey.
	Bad string
}

// Call is one answer of a model.
type Call struct {
	At    time.Time `bson:"at"`
	Model string    `bson:"model"`
	USD   float64   `bson:"usd"`
	// Unpriced is the number of tokens when the model has no known price.
	Unpriced int64 `bson:"unpriced,omitempty"`
}

// ReadsOn says whether a model reads the new commits too.
func (s *Scan) ReadsOn() bool { return s.On() && s.Models }

// ReadCheckpoint is Checkpoint for the reading by a model.
func (s *Scan) ReadCheckpoint(repo string) string { return at(s.ReadRepos, repo) }

// ReadPassable is Passable for a problem of the reading by a model.
func (s *Scan) ReadPassable(p *Problem) bool {
	return s.ReadsOn() && p.Lasting() && !p.Passed && s.ReadCheckpoint(p.Repo) == p.From
}
