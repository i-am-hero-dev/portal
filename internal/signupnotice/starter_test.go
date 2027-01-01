package signupnotice

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/auth/model"
)

// fakeTemporal remembers which workflow ids were started and refuses a
// second start of one, as Temporal does with REJECT_DUPLICATE.
type fakeTemporal struct {
	client.Client
	started map[string]bool
	opts    client.StartWorkflowOptions
}

//nolint:gocritic // the signature is client.Client's
func (f *fakeTemporal) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) {
	f.opts = o
	if f.started[o.ID] {
		return nil, serviceerror.NewWorkflowExecutionAlreadyStarted("started", "", "")
	}
	f.started[o.ID] = true
	return nil, nil
}

// S2: one notice per user. The id is the user's and a second start (a retry
// in the hub) is refused by Temporal and treated as done, not as an error.
func TestStarter_OneNoticePerUser(t *testing.T) {
	tc := &fakeTemporal{started: map[string]bool{}}
	s := NewStarter(tc, "main")
	u := &model.User{ID: bson.NewObjectID(), Email: "a@example.com", Signup: &model.Signup{Country: "UA"}}

	require.NoError(t, s.Start(context.Background(), u))
	require.Equal(t, "signup-notice-"+u.IDHex(), tc.opts.ID)
	require.Equal(t, enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, tc.opts.WorkflowIDReusePolicy)
	require.NoError(t, s.Start(context.Background(), u), "a second start is not an error")
	require.Len(t, tc.started, 1)
}
