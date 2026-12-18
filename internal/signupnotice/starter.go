package signupnotice

import (
	"context"
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
)

// Starter starts the notice from the hub when the auth service creates a user.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter is a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// Hook is the auth service's SignupHook.
func (s *Starter) Hook() auth.SignupHook { return s.Start }

// Start starts the workflow for u. The id is the user id with a policy that
// refuses a second run, even after the first finished: one notice per user.
func (s *Starter) Start(ctx context.Context, u *model.User) error {
	in := Input{UserID: u.IDHex(), Email: u.Email, DisplayName: u.DisplayName, CreatedAt: u.CreatedAt}
	if u.Signup != nil {
		in.Signup = *u.Signup
	}
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: WorkflowID(in.UserID), TaskQueue: s.queue,
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}, WorkflowName, &in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &started) {
		return nil // already announced
	}
	if err != nil {
		return fmt.Errorf("start new user notice: %w", err)
	}
	return nil
}

// WorkflowID is one per user, which is what makes the notice happen once.
func WorkflowID(userID string) string { return "signup-notice-" + userID }
