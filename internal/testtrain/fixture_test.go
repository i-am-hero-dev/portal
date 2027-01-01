package testtrain_test

import (
	"errors"
	"strings"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/utc"
)

const (
	shop        = "acme/shop"
	browser     = "browser"
	integration = "integration"
)

var (
	shaA    = strings.Repeat("a1", 20)
	shaB    = strings.Repeat("b2", 20)
	errAway = errors.New("the database is away")
	taskID  = bson.NewObjectID()
)

// kinds are what the repo names: a change of a page needs both, one of Go the second.
func kinds() []testtrain.Kind {
	return []testtrain.Kind{
		{Name: browser, Paths: []string{"**/*.templ"}, Command: "make e2e", Limit: time.Hour},
		{Name: integration, Paths: []string{"**/*.go", "**/*.templ"}, Command: "make it", Limit: time.Hour},
	}
}

// trainOf is the stored train of a commit of the shop that waits for the kinds.
func trainOf(sha string, wants ...testtrain.Kind) testtrain.Train {
	return testtrain.Train{
		ID: bson.NewObjectID(), TenantID: "acme", OwnerID: "alice", TaskID: taskID, Repo: shop, SHA: sha,
		Kinds: wants, AskedAt: utc.Now(), HandOver: bson.NewObjectID(),
	}
}

// jobOf is the job of the kind that the train waits for, as it is stored in that state.
func jobOf(tr *testtrain.Train, kind, state string) testtrain.Job {
	j := testtrain.Job{ID: bson.NewObjectID(), TenantID: "acme", OwnerID: "alice", TaskIDs: []bson.ObjectID{taskID}, Repo: tr.Repo, SHA: tr.SHA, Kind: kind, State: state}
	for i := range tr.Kinds {
		if tr.Kinds[i].Name == kind {
			j.Run = tr.Kinds[i].Run
		}
	}
	if state != testtrain.Waiting {
		now := utc.Now()
		started := now.Add(-90 * time.Second)
		j.StartedAt, j.RunnerName = &started, "mac"
		if state != testtrain.Running {
			j.EndedAt = &now
		}
	}
	return j
}

// planOf is a settled plan with these trains.
func planOf(trains ...testtrain.Train) *testtrain.Plan {
	return &testtrain.Plan{TaskID: taskID, TenantID: "acme", Asked: 1, Done: 1, Turn: 1, Ended: 1, Gen: 1, Trains: trains}
}

// script has the calls of all its mocks come one after another, each once.
type script struct{ last *mock.Call }

func (s *script) next(c *mock.Call) {
	c.Once()
	if s.last != nil {
		c.NotBefore(s.last)
	}
	s.last = c
}
