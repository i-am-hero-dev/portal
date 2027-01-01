package taskpr_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	automocks "iamhero.dev/internal/automerge/mocks"
	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/internal/taskpr/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

type opening struct {
	svc      *taskpr.Service
	github   *mocks.GitHub
	policies *mocks.Policies
	links    *mocks.Links
	records  *deliverymocks.Storage
	judge    *automocks.Again
	ctx      context.Context
	task     *taskmodel.Task
}

// newOpening is DEMO-1 of a project whose one repo is acme/app, opened by alice's agent.
func newOpening(t *testing.T) *opening {
	t.Helper()
	runs := automocks.NewRuns(t)
	o := &opening{
		github: mocks.NewGitHub(t), policies: mocks.NewPolicies(t), links: mocks.NewLinks(t), records: deliverymocks.NewStorage(t), judge: automocks.NewAgain(t),
		ctx:  actor.Set(tenant.Set(t.Context(), "u1"), actor.Actor{ID: "tok#s1", Type: actor.TypeAgent}),
		task: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "count the rows"},
	}
	runs.EXPECT().PRs(mock.Anything, o.task.ID).Return(nil, nil).Maybe()
	o.svc = &taskpr.Service{
		GitHub: o.github, Policies: o.policies, Links: o.links, Records: o.records, Judge: o.judge, Runs: runs, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	return o
}

func TestOpen_OnlyARepoOfTheProject(t *testing.T) {
	o := newOpening(t)
	_, err := o.svc.Open(o.ctx, o.task, "acme/other")
	require.ErrorContains(t, err, "not a confirmed repo")
}

// Nothing is opened while what the repo asks for cannot be stored, so a pull request on
// record is never one of a repo that iamhero knows nothing about.
func TestOpen_NothingWhileWhatTheRepoAsksForCannotBeStored(t *testing.T) {
	o := newOpening(t)
	o.records.EXPECT().Find(mock.Anything, o.task.ID).Return(nil, delivery.ErrNotFound)
	o.github.EXPECT().Rules(mock.Anything, "u1", "acme/app").Return(prpolicy.Policy{Required: true}, nil)
	o.policies.EXPECT().Keep(mock.Anything, "acme/app", true).Return(errors.New("the store is away"))
	_, err := o.svc.Open(o.ctx, o.task, "acme/app")
	require.ErrorContains(t, err, "call open_pr again")
}

// What it opens goes on record with who asked, is linked on the task and judged at once: the
// checks may have ended before. A call that finds it again records nothing new.
func TestOpen_RecordsLinksAndHasItJudged(t *testing.T) {
	o := newOpening(t)
	const url, head = "https://github.com/acme/app/pull/7", "a1b2c3d400112233445566778899aabbccddeeff"
	stored := &model.Delivery{TaskID: o.task.ID}
	o.records.EXPECT().Find(mock.Anything, o.task.ID).Return(stored, nil)
	o.records.EXPECT().Save(mock.Anything, mock.MatchedBy(func(d *model.Delivery) bool {
		return len(d.Opened) == 1 && d.Opened[0].Number == 7 && d.Opened[0].By == "tok#s1"
	})).Return(nil).Once()
	o.github.EXPECT().Rules(mock.Anything, "u1", "acme/app").Return(prpolicy.Policy{}, nil)
	o.policies.EXPECT().Keep(mock.Anything, "acme/app", false).Return(nil)
	o.github.EXPECT().Open(mock.Anything, mock.MatchedBy(func(u *ghinstall.Use) bool { return u.TenantID == "u1" }), "acme/app", mock.MatchedBy(func(d *taskpr.Draft) bool {
		return d.Branch == "hero/DEMO-1" && d.Title == "DEMO-1: count the rows" && d.Mark == "<!-- iamhero:task:"+o.task.ID.Hex()+" -->"
	})).Return(taskpr.Opened{Number: 7, URL: url, HeadSHA: head}, nil)
	o.links.EXPECT().AddLink(mock.Anything, o.task.ID.Hex(), mock.MatchedBy(func(l taskmodel.Link) bool { return l.Kind == "pr" && l.URL == url })).Return(o.task, nil)
	o.judge.EXPECT().Again(mock.Anything, mock.MatchedBy(func(r delivery.AutoMergeRequest) bool { return r.PR == 7 && r.SHA == head })).Return(nil)

	looks := deliverymocks.NewLabelLooks(t)
	looks.EXPECT().Look(mock.Anything, "u1", o.task.ID).Return(nil).Times(2) // also the call that finds it again
	o.svc.Labels = looks
	for range 2 {
		pr, err := o.svc.Open(o.ctx, o.task, " Acme/App ")
		require.NoError(t, err)
		assert.Equal(t, 7, pr.Number)
	}
}
