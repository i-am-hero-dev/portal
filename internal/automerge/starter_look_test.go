package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"iamhero.dev/internal/delivery"
)

func TestStarter_Look(t *testing.T) {
	flow, ids, on := &mocks.Client{}, []string{}, true
	started := func(short bool) *mock.Call {
		swept := mock.MatchedBy(func(in Input) bool { return in.Swept && in.SHA == sha1 && in.Short == short })
		return flow.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, swept).Run(func(a mock.Arguments) {
			o, ok := a.Get(1).(client.StartWorkflowOptions)
			require.True(t, ok)
			require.Equal(t, !short, o.WorkflowExecutionErrorWhenAlreadyStarted)
			ids = append(ids, o.ID)
		})
	}
	started(false).Return(nil, nil).Once()
	s := NewStarter(flow, "q", func(context.Context, bson.ObjectID) (bool, error) { return on, nil })
	req := delivery.AutoMergeRequest{TenantID: "alice", TaskID: bson.NewObjectID(), Repo: "acme/app", PR: 7, SHA: sha1}
	require.NoError(t, s.Look(t.Context(), req, "zero"))
	require.Len(t, ids, 1, "the one with all its waits is enough")
	started(false).Return(nil, serviceerror.NewWorkflowExecutionAlreadyStarted("runs", "", ""))
	started(true).Return(nil, nil)
	for _, pass := range []string{"one", "one", "two"} {
		require.NoError(t, s.Look(t.Context(), req, pass))
	}
	_, own := s.workflow(req)
	require.Len(t, ids, 7)
	assert.Equal(t, []string{ids[0], ids[0], ids[0]}, []string{ids[1], ids[3], ids[5]})
	assert.Equal(t, ids[2], ids[4], "a pass that is tried again")
	assert.NotEqual(t, ids[4], ids[6])
	assert.NotContains(t, ids, own.ID, "it does not join the workflow of the pull request")
	on = false
	require.NoError(t, s.Look(t.Context(), req, "three"))
	assert.Len(t, ids, 7, "auto-merge is off")
}
