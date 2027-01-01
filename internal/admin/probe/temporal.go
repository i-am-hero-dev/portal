// Package probe asks Temporal whether the waiter is alive and how many
// workflows failed. It lives apart from the Mongo storage because the answer
// comes from a server, not from a collection.
package probe

import (
	"context"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/auth/mailjob"
)

// askTimeout bounds each call made by the background sampler.
const askTimeout = 3 * time.Second

// Temporal is the part of the Temporal client the probe uses (a narrow
// interface so a test can answer without a server).
type Temporal interface {
	DescribeTaskQueue(ctx context.Context, taskQueue string, t enumspb.TaskQueueType) (*workflowservice.DescribeTaskQueueResponse, error)
	CountWorkflow(ctx context.Context, req *workflowservice.CountWorkflowExecutionsRequest) (*workflowservice.CountWorkflowExecutionsResponse, error)
}

var _ Temporal = (client.Client)(nil)

// Probe reads the waiter's state from Temporal.
type Probe struct {
	tc    Temporal
	queue string
}

// New builds a probe for the waiter's main task queue. tc may be nil only
// when the caller does not build a probe at all.
func New(tc Temporal, queue string) *Probe { return &Probe{tc: tc, queue: queue} }

// Waiter reports the pollers of the queue and the newest poll time.
func (p *Probe) Waiter(ctx context.Context) (model.Waiter, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	resp, err := p.tc.DescribeTaskQueue(ctx, p.queue, enumspb.TASK_QUEUE_TYPE_WORKFLOW)
	if err != nil {
		return model.Waiter{}, fmt.Errorf("describe task queue %q: %w", p.queue, err)
	}
	w := model.Waiter{Known: true, Pollers: len(resp.GetPollers())}
	for _, poller := range resp.GetPollers() {
		if poller.GetLastAccessTime() == nil {
			continue
		}
		if at := poller.GetLastAccessTime().AsTime(); w.LastPollAt == nil || at.After(*w.LastPollAt) {
			w.LastPollAt = &at
		}
	}
	return w, nil
}

// FailedWorkflows counts workflows that failed or timed out and closed at or
// after from.
func (p *Probe) FailedWorkflows(ctx context.Context, from time.Time) (int64, error) {
	return p.countFailures(ctx, from, "")
}

// FailedMagicLinkMail counts terminal delivery failures and timeouts.
func (p *Probe) FailedMagicLinkMail(ctx context.Context, from time.Time) (int64, error) {
	return p.countFailures(ctx, from, mailjob.WorkflowName)
}

func (p *Probe) countFailures(ctx context.Context, from time.Time, name string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	// from is formatted by us, never taken from input, so the query is built
	// from constants and one timestamp.
	q := fmt.Sprintf(`(ExecutionStatus = "Failed" OR ExecutionStatus = "TimedOut") AND CloseTime >= "%s"`, from.UTC().Format(time.RFC3339))
	if name != "" {
		q += fmt.Sprintf(` AND WorkflowType = "%s"`, name)
	}
	resp, err := p.tc.CountWorkflow(ctx, &workflowservice.CountWorkflowExecutionsRequest{Query: q})
	if err != nil {
		return 0, fmt.Errorf("count failed workflows: %w", err)
	}
	return resp.GetCount(), nil
}
