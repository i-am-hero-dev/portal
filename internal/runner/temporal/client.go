package temporal

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

var _ runner.Workflows = (*Client)(nil)

// Client starts and signals run workflows from the hub. A nil Temporal
// client (hub started without Temporal) refuses to start runs.
type Client struct {
	tc        client.Client
	taskQueue string
}

// TaskQueue is the queue of the run worker in the waiter.
const TaskQueue = "runs"

// NewClient creates the client. tc must be dialled on the runs namespace.
func NewClient(tc client.Client) *Client {
	return &Client{tc: tc, taskQueue: TaskQueue}
}

// StartRun starts the run's workflow.
func (c *Client) StartRun(ctx context.Context, r *model.Run) error {
	if c.tc == nil {
		return runner.ErrNoWorkflows
	}
	_, err := c.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: r.WorkflowID(), TaskQueue: c.taskQueue},
		WorkflowName, Input{TenantID: r.TenantID, RunID: r.ID.Hex()})
	if err != nil {
		return fmt.Errorf("execute run workflow: %w", err)
	}
	return nil
}

// Signal tells the workflow the run's state changed.
func (c *Client) Signal(ctx context.Context, r *model.Run) error {
	if c.tc == nil {
		return runner.ErrNoWorkflows
	}
	if err := c.tc.SignalWorkflow(ctx, r.WorkflowID(), "", SignalChanged, r.State); err != nil {
		return fmt.Errorf("signal run workflow: %w", err)
	}
	return nil
}
