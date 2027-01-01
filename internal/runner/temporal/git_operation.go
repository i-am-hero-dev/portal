package temporal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const gitOperationWorkflow = "runner.github_operation"
const gitOperationActivity = "runner.perform_github_operation"

type GitOperations struct {
	Client client.Client
	Queue  string
}

func gitWorkflowID(in *service.GitOperation) string {
	// Omit the mutable display name
	// so renaming a runner while an operation is pending keeps it reachable.
	key := *in
	key.RunnerName = ""
	raw, _ := json.Marshal(key)
	sum := sha256.Sum256(raw)
	return "runner-git-" + hex.EncodeToString(sum[:])
}

func (g GitOperations) Status(ctx context.Context, in *service.GitOperation, poll bool) (out service.GitResult, done bool, statusErr error) {
	defer func() {
		var deadline *serviceerror.DeadlineExceeded
		if poll && (errors.Is(statusErr, context.DeadlineExceeded) || errors.As(statusErr, &deadline)) {
			statusErr = nil
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 65*time.Millisecond)
	defer cancel()
	id := gitWorkflowID(in)
	if !poll {
		_, err := g.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
			ID: id, TaskQueue: g.Queue, WorkflowExecutionTimeout: 2 * time.Minute,
			WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
			WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		}, gitOperationWorkflow, in)
		var started *serviceerror.WorkflowExecutionAlreadyStarted
		if err != nil && !errors.As(err, &started) {
			return service.GitResult{}, false, err
		}
		return service.GitResult{}, false, nil
	}
	desc, err := g.Client.DescribeWorkflow(ctx, id, "")
	if err != nil {
		var missing *serviceerror.NotFound
		if errors.As(err, &missing) {
			return service.GitResult{}, false, errx.NotFound("GitHub operation was not found")
		}
		return service.GitResult{}, false, err
	}
	switch desc.RawResponse.GetWorkflowExecutionInfo().GetStatus() {
	case enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING:
		return service.GitResult{}, false, nil
	case enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED:
		if err = g.Client.GetWorkflow(ctx, id, "").Get(ctx, &out); err != nil {
			return service.GitResult{}, false, err
		}
		return out, true, nil
	default:
		return service.GitResult{}, true, errx.Conflict("GitHub operation did not finish")
	}
}

func runGitOperation(ctx workflow.Context, in *service.GitOperation) (service.GitResult, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 35 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	var out service.GitResult
	err := workflow.ExecuteActivity(ctx, gitOperationActivity, in).Get(ctx, &out)
	return out, err
}

func RegisterGitOperations(w worker.Worker, s *service.Runs) {
	w.RegisterWorkflowWithOptions(runGitOperation, workflow.RegisterOptions{Name: gitOperationWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context, in *service.GitOperation) (service.GitResult, error) {
		ctx = service.AsRunner(tenant.Set(ctx, in.TenantID), in.Runner())
		result, err := s.RunGitOperation(ctx, in)
		if err == nil {
			return result, nil
		}
		if errors.Is(err, runner.ErrStaleEpoch) {
			return service.GitResult{StaleEpoch: true}, nil
		}
		if code := errx.HTTPStatus(err); code >= 400 && code < 500 {
			return service.GitResult{Code: code, Reason: err.Error(), NoToken: errors.Is(err, ghinstall.ErrTokenNotCached)}, nil
		}
		return service.GitResult{}, errors.New("GitHub operation failed")
	}, activity.RegisterOptions{Name: gitOperationActivity})
}
