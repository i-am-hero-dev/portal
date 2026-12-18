package automerge

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/delivery"
)

var _ delivery.AutoMergeTrigger = (*Starter)(nil)

// Starter starts the auto-merge workflow from the hub's webhook handler.
type Starter struct {
	tc      client.Client
	queue   string
	enabled func(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// NewStarter is a Starter on the waiter's main task queue. enabled is the
// project's setting, asked first, so a project that did not opt in starts
// nothing.
func NewStarter(tc client.Client, queue string, enabled func(ctx context.Context, projectID bson.ObjectID) (bool, error)) *Starter {
	return &Starter{tc: tc, queue: queue, enabled: enabled}
}

// Trigger starts the workflow of (task, PR, head sha). The id makes it
// idempotent: a second check run of the same head, or a redelivered
// webhook, attaches to the running workflow instead of starting another.
func (s *Starter) Trigger(ctx context.Context, req delivery.AutoMergeRequest) error {
	on, err := s.enabled(ctx, req.ProjectID)
	if err != nil {
		return fmt.Errorf("read auto-merge setting: %w", err)
	}
	if !on {
		return nil
	}
	in := Input{TenantID: req.TenantID, TaskID: req.TaskID.Hex(), Repo: req.Repo, PR: req.PR, SHA: req.SHA}
	_, err = s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       fmt.Sprintf("automerge-%s-%d-%s", in.TaskID, in.PR, in.SHA),
		TaskQueue:                s.queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start auto-merge workflow: %w", err)
	}
	return nil
}
