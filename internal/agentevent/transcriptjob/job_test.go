package transcriptjob

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

func TestWorkflow_RunsTheActivity(t *testing.T) {
	env := temporaltest.NewEnv()
	in := Input{TenantID: "t", SessionID: "s", Version: bson.NewObjectID().Hex()}
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: Activity})
	env.OnActivity(Activity, mock.Anything, in).Return(nil).Once()
	env.ExecuteWorkflow(Clean, in)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

// recordProc records what the activity hands to the cleaner.
type recordProc struct {
	tenant  string
	owner   string
	session string
	version bson.ObjectID
}

func (r *recordProc) Process(ctx context.Context, sid string, v bson.ObjectID) error {
	r.tenant, r.owner, r.session, r.version = tenant.Get(ctx), actor.Owner(ctx), sid, v
	return nil
}

// The registered activity sets the tenant and the owner on the context,
// because the storage under it filters by them, and passes the upload's version on.
func TestActivity_SetsTheTenantAndPassesTheVersion(t *testing.T) {
	env := temporaltest.NewEnv()
	p := &recordProc{}
	env.RegisterWorkflowWithOptions(Clean, workflow.RegisterOptions{Name: Workflow})
	env.RegisterActivityWithOptions(activityFunc(p), activity.RegisterOptions{Name: Activity})
	v := bson.NewObjectID()
	env.ExecuteWorkflow(Workflow, Input{TenantID: "team", OwnerID: "alice", SessionID: "s1", Version: v.Hex()})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, "team", p.tenant)
	assert.Equal(t, "alice", p.owner)
	assert.Equal(t, "s1", p.session)
	assert.Equal(t, v, p.version)
}

func TestActivity_BadInputIsNotRetried(t *testing.T) {
	env := temporaltest.NewEnv()
	p := &recordProc{}
	env.RegisterWorkflowWithOptions(Clean, workflow.RegisterOptions{Name: Workflow})
	env.RegisterActivityWithOptions(activityFunc(p), activity.RegisterOptions{Name: Activity})
	env.ExecuteWorkflow(Workflow, Input{TenantID: "u1", SessionID: "s1", Version: "nope"})
	require.Error(t, env.GetWorkflowError())
	assert.Empty(t, p.session, "the cleaner is never called with a bad version")
}

type startClient struct {
	client.Client
	args []any
}

func (c *startClient) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) { //nolint:gocritic // the SDK's signature
	c.args = args
	return nil, nil
}

// The job says whose session it cleans: the worker has no request to ask.
func TestStarter_PassesTheOwner(t *testing.T) {
	c := &startClient{}
	require.NoError(t, NewStarter(c, "q").Start(context.Background(), agentevent.TranscriptJob{TenantID: "team", OwnerID: "alice", SessionID: "s1", Version: bson.NewObjectID()}))
	require.Len(t, c.args, 1)
	assert.Equal(t, "alice", c.args[0].(Input).OwnerID)
}
