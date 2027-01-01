package prodcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

type fakeStore struct {
	t      *model.Task
	stored []model.ProdCheck
}

func (f *fakeStore) FindByID(context.Context, bson.ObjectID) (*model.Task, error) { return f.t, nil }
func (f *fakeStore) SetProdChecks(_ context.Context, _ bson.ObjectID, c []model.ProdCheck) error {
	f.stored = c
	return nil
}

type fakePub struct{ n int }

func (p *fakePub) Publish(context.Context, *eventmodel.Event) error { p.n++; return nil }
func (p *fakePub) Close() error                                     { return nil }

func TestRunTask_ChecksEveryProdScenarioAndStores(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	id := bson.NewObjectID()
	st := &fakeStore{t: &model.Task{ID: id, Scenarios: []model.Scenario{
		{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET " + srv.URL + "\nexpect status 200"},
		{ID: "S2", Tag: "prod", Text: "@prod\nScenario: wrong\nThen GET " + srv.URL + "\nexpect status 503"},
		{ID: "S3", Tag: "manual", Text: "Scenario: x\nThen y"},
	}}}
	pub := &fakePub{}
	out, err := runTask(context.Background(), st, pub, testChecker(srv), nil, Input{TenantID: "t1", TaskID: id.Hex()})
	require.NoError(t, err)
	require.Equal(t, Output{Passed: 1, Failed: 1}, out)
	require.Len(t, st.stored, 2)
	require.Equal(t, "S1", st.stored[0].ScenarioID)
	require.True(t, st.stored[0].Pass)
	require.Equal(t, "status 200, expected 503", st.stored[1].Reason)
	require.Equal(t, 1, pub.n, "open pages are told")
}

func TestWorkflow_RunsTheActivity(t *testing.T) {
	env := temporaltest.NewEnv()
	env.RegisterActivityWithOptions(func(context.Context, Input) (Output, error) { return Output{Passed: 2}, nil }, activityOpts())
	env.ExecuteWorkflow(Workflow, Input{TenantID: "t1", TaskID: bson.NewObjectID().Hex()})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var out Output
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Equal(t, 2, out.Passed)
}

func activityOpts() activity.RegisterOptions { return activity.RegisterOptions{Name: ActivityName} }

// Only a task in review that passed everything is worth another look.
func TestRunTask_TellsWhenAllPassed(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	for name, tc := range map[string]struct {
		status string
		expect string
		want   int
	}{
		"passed":          {model.StatusReview, "200", 1},
		"failed":          {model.StatusReview, "503", 0},
		"not handed over": {model.StatusInProgress, "200", 0},
	} {
		id, told := bson.NewObjectID(), 0
		st := &fakeStore{t: &model.Task{ID: id, Status: tc.status, Scenarios: []model.Scenario{
			{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET " + srv.URL + "\nexpect status " + tc.expect},
		}}}
		passed := func(_ context.Context, got bson.ObjectID) error {
			require.Equal(t, id, got)
			told++
			return nil
		}
		_, err := runTask(context.Background(), st, &fakePub{}, testChecker(srv), passed, Input{TenantID: "t1", TaskID: id.Hex()})
		require.NoError(t, err)
		require.Equal(t, tc.want, told, name)
	}
}
