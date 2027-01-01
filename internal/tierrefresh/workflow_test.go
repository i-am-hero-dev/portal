package tierrefresh

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

type fakeTiers func() error

func (f fakeTiers) RefreshRepo(context.Context, []tasktier.RepoUse) error { return f() }

type fakeUses []tasktier.RepoUse

func (f fakeUses) List(context.Context) ([]tasktier.RepoUse, error) { return f, nil }

func (f fakeUses) ListTenant(context.Context) ([]tasktier.RepoUse, error) { return f, nil }

// Many signals during one read cause exactly one more; those before it, none.
func TestWorkflow_SignalsDuringAReadCauseOneMore(t *testing.T) {
	env := temporaltest.NewEnv()
	reads := 0
	Register(env, &Activity{Uses: fakeUses{}, Log: zap.NewNop(), Tiers: fakeTiers(func() error {
		if reads++; reads == 1 {
			for range 3 {
				env.SignalWorkflow(againSignal, nil)
			}
		}
		return nil
	})})
	env.ExecuteWorkflow(WorkflowName, "acme/app")
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, 2, reads)
}

func TestWorkflow_GivesUpWithTheError(t *testing.T) {
	env := temporaltest.NewEnv()
	reads := 0
	Register(env, &Activity{Uses: fakeUses{}, Log: zap.NewNop(), Tiers: fakeTiers(func() error { reads++; return errors.New("github down") })})
	env.ExecuteWorkflow(WorkflowName, "acme/app")
	require.ErrorContains(t, env.GetWorkflowError(), "github down")
	assert.Equal(t, 10, reads)
}

func TestStarter_OneWorkflowPerRepo(t *testing.T) {
	c := &mocks.Client{}
	c.On("SignalWithStartWorkflow", mock.Anything, "tier-refresh-acme/app", againSignal, nil,
		client.StartWorkflowOptions{TaskQueue: "q"}, WorkflowName, "acme/app").Return(&mocks.WorkflowRun{}, nil).Twice()
	s := NewStarter(c, "q")
	require.NoError(t, s.Start(context.Background(), "Acme/App"))
	require.NoError(t, s.Start(context.Background(), "acme/app"))
	c.AssertExpectations(t)
}

func TestStartAll_OneFailureDoesNotStopTheOthers(t *testing.T) {
	var started []string
	a := &Activity{Log: zap.NewNop(), Uses: fakeUses{{Repo: "acme/b"}, {Repo: "acme/a"}, {Repo: "acme/b"}}, Start: func(_ context.Context, repo string) error {
		started = append(started, repo)
		if repo == "acme/a" {
			return errors.New("no")
		}
		return nil
	}}
	require.Error(t, a.StartAll(context.Background()))
	assert.Equal(t, []string{"acme/a", "acme/b"}, started)
}

type repoIs struct {
	repo string
	err  error
}

func (r repoIs) ProjectRepo(context.Context, bson.ObjectID) (string, error) { return r.repo, r.err }

// A change of the project never fails or hangs because of the refresh.
func TestRepoChange_FailuresStayInside(t *testing.T) {
	var asked []string
	start := func(ctx context.Context, repo string) error {
		asked = append(asked, repo)
		_, bounded := ctx.Deadline()
		assert.True(t, bounded, "Temporal may not answer")
		return errors.New("no Temporal")
	}
	for _, r := range []repoIs{{err: errors.New("no Mongo")}, {}, {repo: "acme/app"}} {
		NewRepoChange(r, start, zap.NewNop()).Project(context.Background(), bson.NewObjectID())
	}
	assert.Equal(t, []string{"acme/app"}, asked)
}
