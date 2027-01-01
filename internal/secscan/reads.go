package secscan

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
)

// ErrAuthorUnknown: nobody can say which models wrote a commit.
var ErrAuthorUnknown = errors.New("the author of the commit is not known")

// Reads keeps what a model read. A repo has a checkpoint of its own for that.
type Reads interface {
	// MoveRead is Store.Move for the reading by a model: also only while that is on and was
	// turned off readOffs times.
	MoveRead(ctx context.Context, projectID bson.ObjectID, offs, readOffs int, repo, from, to string) error
	// PassRead is Store.Pass for a problem of the reading by a model.
	PassRead(ctx context.Context, projectID bson.ObjectID, repo, from, to string) error

	// ReadOf returns what is noted about a commit; one that no model was asked about is empty.
	ReadOf(ctx context.Context, projectID bson.ObjectID, repo, sha string) (*model.Read, error)
	// ReadInFull returns those of the commits that were read in full.
	ReadInFull(ctx context.Context, projectID bson.ObjectID, repo string, shas []string) (map[string]bool, error)
	// Answered notes an answer of a model, a useless one too: its price and what it says, in
	// one write, so that nothing that was paid has to be asked again.
	Answered(ctx context.Context, projectID bson.ObjectID, repo, sha string, a *model.Answer) error
	// CommitRead notes that the commit was read in full.
	CommitRead(ctx context.Context, projectID bson.ObjectID, repo, sha string, at time.Time) error
	// Spent sums the answers since a moment.
	Spent(ctx context.Context, projectID bson.ObjectID, since time.Time) (usd float64, unpriced bool, err error)
}

// ReadInput names a commit for a model, and when to stop: once the scan was turned off or
// the repo no longer stands at From.
type ReadInput struct {
	Repo     string `json:"repo"`
	SHA      string `json:"sha"`
	From     string `json:"from"`
	Offs     int    `json:"offs,omitempty"`
	ReadOffs int    `json:"readOffs,omitempty"`
	// Since is when the scan began: what was found before is not counted again.
	Since time.Time `json:"since"`
}

// ReadResult says how that ended.
type ReadResult struct {
	Found int `json:"found,omitempty"`
	// Why is empty when the commit was read. Stop: it has nothing to do with this commit,
	// so no other is read in this scan either.
	Why  string `json:"why,omitempty"`
	Stop bool   `json:"stop,omitempty"`
	// Asked: a model was asked, which costs money.
	Asked bool `json:"asked,omitempty"`
}
