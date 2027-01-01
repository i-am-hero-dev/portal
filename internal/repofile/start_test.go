package repofile_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	temporalmocks "go.temporal.io/sdk/mocks"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/pkg/tenant"
)

// The hub asks the waiter once per edit, with the tenant and the id of the
// task. The workflow id and the signal are those that a running read waits for.
func TestStarter_AsksForOneReadOfTheTask(t *testing.T) {
	id := bson.NewObjectID()
	workflowID := "repofile-" + id.Hex()
	tc := temporalmocks.NewClient(t)
	tc.On("SignalWithStartWorkflow", mock.Anything, workflowID, "again", nil,
		client.StartWorkflowOptions{ID: workflowID, TaskQueue: "q"}, repofile.WorkflowName,
		repofile.Input{TenantID: "alice", TaskID: id.Hex()}).Return(temporalmocks.NewWorkflowRun(t), nil).Once()

	start := &repofile.Starter{TC: tc, Queue: "q"}
	require.NoError(t, start.OnLinkFiles(tenant.Set(context.Background(), "alice"), id, nil))
}
