package publish

import (
	"context"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Starter is the hub's side: it checks a question that asks to publish, and starts
// the workflow on the owner's yes.
type Starter struct {
	TC        client.Client
	Queue     string
	Libraries []Library
	Verdicts  Verdicts
}

var _ task.Publisher = (*Starter)(nil)

// CheckPublish implements task.Publisher.
func (s *Starter) CheckPublish(ctx context.Context, t *taskmodel.Task, p *taskmodel.Publish) error {
	return allowed(ctx, s.Libraries, s.Verdicts, t, p)
}

// StartPublish implements task.Publisher. Only the person whose account it is
// publishes: iamhero acts with their GitHub connection. A second press replaces the
// workflow that runs, which may have looked for the answer in vain; what it did at
// GitHub is found again. There is no time limit, so that every end is told.
func (s *Starter) StartPublish(ctx context.Context, taskID, questionID string) error {
	account := tenant.MustGet(ctx)
	if actor.OwnerOr(ctx, account) != account {
		return errx.Forbidden("only the owner of this account can publish; your own words can still answer the question")
	}
	in := newInput(account, taskID, questionID)
	_, err := s.TC.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "publish-" + taskID + "-" + questionID, TaskQueue: s.Queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_TERMINATE_EXISTING,
	}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start publishing: %w", err)
	}
	return nil
}
