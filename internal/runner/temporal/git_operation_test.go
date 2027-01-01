package temporal

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/temporaltest"
)

func TestGitOperationWorkflow_RetriesOutsideTheHandler(t *testing.T) {
	env := temporaltest.NewEnv()
	in := &service.GitOperation{ID: "operation", TenantID: "tenant", RunnerID: bson.NewObjectID(), Kind: service.GitPull}
	attempts := 0
	env.RegisterActivityWithOptions(func(_ context.Context, got *service.GitOperation) (service.GitResult, error) {
		require.Equal(t, in, got)
		attempts++
		if attempts == 1 {
			return service.GitResult{}, errors.New("GitHub unavailable")
		}
		return service.GitResult{}, nil
	}, activity.RegisterOptions{Name: gitOperationActivity})
	env.ExecuteWorkflow(runGitOperation, in)
	require.NoError(t, env.GetWorkflowError())
	require.Equal(t, 2, attempts)
	var out service.GitResult
	require.NoError(t, env.GetWorkflowResult(&out))
	require.Empty(t, out)
}

func TestGitWorkflowIDIncludesTenantRunnerAndOperationInput(t *testing.T) {
	in := service.GitOperation{ID: "id", Kind: service.GitPush, TenantID: "tenant", RunnerID: bson.NewObjectID(), Repo: "owner/repo"}
	id := gitWorkflowID(&in)
	in.RunnerName = "renamed"
	require.Equal(t, id, gitWorkflowID(&in))
	for _, mutate := range []func(*service.GitOperation){
		func(in *service.GitOperation) { in.TenantID = "other" },
		func(in *service.GitOperation) { in.RunnerID = bson.NewObjectID() },
		func(in *service.GitOperation) { in.Repo = "another/repo" },
		func(in *service.GitOperation) { in.Kind = service.GitPull },
		func(in *service.GitOperation) { in.Again = true },
	} {
		changed := in
		mutate(&changed)
		require.NotEqual(t, id, gitWorkflowID(&changed))
	}
}

type delayedGitStatus struct{ client.Client }

func (delayedGitStatus) DescribeWorkflow(ctx context.Context, _, _ string) (*client.WorkflowExecutionDescription, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestGitOperationPollDeadlineReturnsPending(t *testing.T) {
	job := GitOperations{Client: delayedGitStatus{}}
	out, done, err := job.Status(context.Background(), &service.GitOperation{}, true)
	require.NoError(t, err)
	require.False(t, done)
	require.Empty(t, out)
}
