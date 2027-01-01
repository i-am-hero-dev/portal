package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa/mocks"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	servicemocks "iamhero.dev/internal/epicqa/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	first  = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	second = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"

	twoRoles = "roles:\n  - {name: owner, login: /demo}\n  - {name: member, login: '/demo?as=member'}\n"
)

var errDown = errors.New("the database is away")

// desk is a finished epic with two subtasks, and everything outside of the store.
type desk struct {
	t        *testing.T
	ctx      context.Context
	epic     *taskmodel.Task
	subs     []*taskmodel.Task
	comments []*taskmodel.Comment
	landed   []deliverymodel.Commit
	others   []deliverymodel.Delivery // of other tasks
	away     error                    // the next read of the merges
	models   []string
	unknown  error
	profile  string

	newest  *model.Round // what the store answers, see holds
	checked *model.Round
	records []model.Filing  // the filing records of the epic's rounds
	noOne   string          // why no machine is ready
	runs    []bson.ObjectID // of the calls of Walk
	briefs  []string
	runner  map[bson.ObjectID]string
	store   *mocks.Storage
	walks   *servicemocks.Walks
	rounds  *service.Rounds
	results *service.Results
}

func newDesk(t *testing.T) *desk {
	sub := func(key string) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Status: taskmodel.StatusDone, StatusHistory: []taskmodel.StatusChange{{To: taskmodel.StatusDone}}}
	}
	d := &desk{
		t: t, store: mocks.NewStorage(t), walks: servicemocks.NewWalks(t), ctx: tenant.Set(t.Context(), "alice"), profile: twoRoles, models: []string{"claude-opus-5-6", "gpt-6"},
		subs: []*taskmodel.Task{sub("DEMO-2"), sub("DEMO-3")},
		epic: &taskmodel.Task{
			ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Price list", Description: "People keep a price list.", Status: taskmodel.StatusReview,
			Scenarios: []taskmodel.Scenario{{ID: "S1", Text: "Scenario: an empty title is refused"}, {ID: "S2", Text: "Scenario: a member reads the list"}},
			Questions: []taskmodel.Question{{ID: "Q1", Text: "Who may edit?", Answer: "The owner alone.", AnsweredWith: taskmodel.AnswerOwn}},
		},
		landed: []deliverymodel.Commit{{Repo: "acme/shop", SHA: first, OnDefault: true, At: utc.Now()}},
	}
	d.expectLatest()
	d.expectReady()
	epics := service.Epics{Tasks: d.tasksMock(), Comments: d.commentsMock()}
	merged := d.mergedMock()
	d.results = &service.Results{Epics: epics, Store: d.store, Merged: merged, Now: utc.Now}
	d.rounds = &service.Rounds{
		Epics: epics, Store: d.store, Merged: merged, Models: d.workersMock(), Profiles: d.profilesMock(), Walks: d.walks, Now: utc.Now,
		Runner: func(_ context.Context, id bson.ObjectID) (string, error) { return d.runner[id], nil },
		Repos:  func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/shop", "acme/site"}, nil },
	}
	return d
}

func (d *desk) start() *model.Round {
	d.t.Helper()
	r, err := d.rounds.Start(d.ctx, &service.Ask{EpicID: d.epic.ID, Person: "alice"})
	require.NoError(d.t, err)
	return r
}

// merge brings another commit of the epic to the main branch.
func (d *desk) merge(sha string) {
	d.landed = append(d.landed, deliverymodel.Commit{Repo: "acme/shop", SHA: sha, OnDefault: true, At: utc.Now().Add(time.Minute)})
}
