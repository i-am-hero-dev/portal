package automerge

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/delivery"
)

var (
	_ delivery.AutoMergeTrigger = (*Starter)(nil)
	_ Again                     = (*Starter)(nil)
)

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
	in, opts := s.workflow(req)
	if _, err = s.tc.ExecuteWorkflow(ctx, opts, WorkflowName, in); err != nil {
		return fmt.Errorf("start auto-merge workflow: %w", err)
	}
	return nil
}

// Again is Trigger for a PR whose wait ended: a workflow that still runs looks
// once more, even when it is just about to give up.
func (s *Starter) Again(ctx context.Context, req delivery.AutoMergeRequest) error {
	on, err := s.enabled(ctx, req.ProjectID)
	if err != nil {
		return fmt.Errorf("read auto-merge setting: %w", err)
	}
	if !on {
		return nil
	}
	in, opts := s.workflow(req)
	if _, err = s.tc.SignalWithStartWorkflow(ctx, opts.ID, lookSignal, nil, opts, WorkflowName, in); err != nil {
		return fmt.Errorf("wake auto-merge workflow: %w", err)
	}
	return nil
}

// Look has the head looked at now for a pass of the sweep, by a workflow with all its waits,
// so that what GitHub fails at for long is said in the end. While that one runs the pass
// starts a short look beside it: joined to the first it would be lost in a wait, and a
// signal would take the looks of that wait away. Both are apart from the workflow that
// events start, which needs no ok to send a head back. Several looks at one head are safe.
func (s *Starter) Look(ctx context.Context, req delivery.AutoMergeRequest, pass string) error {
	on, err := s.enabled(ctx, req.ProjectID)
	if err != nil {
		return fmt.Errorf("read auto-merge setting: %w", err)
	}
	if !on {
		return nil
	}
	in, opts := s.workflow(req)
	in.Swept = true
	beside := opts
	beside.ID += "-look-" + pass
	opts.ID += "-swept"
	opts.WorkflowIDConflictPolicy, opts.WorkflowExecutionErrorWhenAlreadyStarted = enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL, true
	_, err = s.tc.ExecuteWorkflow(ctx, opts, WorkflowName, in)
	var runs *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &runs) {
		in.Short = true
		_, err = s.tc.ExecuteWorkflow(ctx, beside, WorkflowName, in)
	}
	if err != nil {
		return fmt.Errorf("start a look of the sweep: %w", err)
	}
	return nil
}

// LookForConflict asks whether a head without the ok conflicts with its base, see
// conflictLook. pass names the pass of the sweep: each push is asked about.
func (s *Starter) LookForConflict(ctx context.Context, req delivery.AutoMergeRequest, pass string) error {
	on, err := s.enabled(ctx, req.ProjectID)
	if err != nil {
		return fmt.Errorf("read auto-merge setting: %w", err)
	}
	if !on {
		return nil
	}
	in, opts := s.workflow(req)
	in.Swept, in.ConflictOnly = true, true
	opts.ID += "-conflict-" + pass
	if _, err = s.tc.ExecuteWorkflow(ctx, opts, WorkflowName, in); err != nil {
		return fmt.Errorf("start a look for a conflict: %w", err)
	}
	return nil
}

func (s *Starter) workflow(req delivery.AutoMergeRequest) (in Input, opts client.StartWorkflowOptions) {
	in = Input{TenantID: req.TenantID, TaskID: req.TaskID.Hex(), Repo: req.Repo, PR: req.PR, SHA: req.SHA}
	return in, client.StartWorkflowOptions{
		ID:                       fmt.Sprintf("automerge-%s-%d-%s", in.TaskID, in.PR, in.SHA),
		TaskQueue:                s.queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}
}
