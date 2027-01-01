package automerge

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
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/temporaltest"
)

// Each pass of the sweep asks by a workflow of its own: a push is not lost in the look of
// the one before, nor in a look that an event started.
func TestStarter_LookForConflict(t *testing.T) {
	flow, on := &mocks.Client{}, true
	var ids []string
	var inputs []Input
	flow.On("ExecuteWorkflow", mock.Anything, mock.Anything, WorkflowName, mock.Anything).Run(func(a mock.Arguments) {
		o, ok := a.Get(1).(client.StartWorkflowOptions)
		require.True(t, ok)
		in, ok := a.Get(3).(Input)
		require.True(t, ok)
		ids, inputs = append(ids, o.ID), append(inputs, in)
	}).Return(nil, nil)
	s := NewStarter(flow, "q", func(context.Context, bson.ObjectID) (bool, error) { return on, nil })
	req := delivery.AutoMergeRequest{TenantID: "alice", TaskID: bson.NewObjectID(), Repo: "acme/app", PR: 7, SHA: sha1}
	for _, pass := range []string{"one", "two"} {
		require.NoError(t, s.LookForConflict(t.Context(), req, pass))
	}
	require.Len(t, ids, 2)
	assert.NotEqual(t, ids[0], ids[1])
	assert.Contains(t, ids[0], "-conflict-one")
	assert.True(t, inputs[0].ConflictOnly && inputs[0].Swept)
	on = false
	require.NoError(t, s.LookForConflict(t.Context(), req, "three"))
	assert.Len(t, ids, 2, "auto-merge is off")
}

// A pull request without the ok that GitHub does not let be read is left alone.
func TestWorkflow_ConflictLookSaysNothingWhenUnreadable(t *testing.T) {
	w, _ := unapprovedWorld(t)
	w.gh.repo.prErr = errors.New("502")
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(w.act.Run, activityOptions())
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true, ConflictOnly: true})
	require.ErrorContains(t, env.GetWorkflowError(), "look for a conflict")
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, w.tasks.moves)
}
