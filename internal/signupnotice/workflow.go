// Package signupnotice tells the owner about every new user: a web push to
// the owner's devices and an email with where the user came from (IP,
// country, browser, referrer, utm). The hub starts one workflow per new user
// (Starter); the waiter runs it. The workflow id is the user id, so a user
// is announced once even if the hub retries the start.
package signupnotice

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/auth/model"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName     = "signupnotice.notify"
	PushActivityName = "signupnotice.push"
	MailActivityName = "signupnotice.mail"
)

// Input is the new user as the hub saw it at creation. It is copied into the
// workflow (not re-read) so the notice says what the sign-up said.
type Input struct {
	UserID      string       `json:"userID"`
	Email       string       `json:"email"`
	DisplayName string       `json:"displayName"`
	CreatedAt   time.Time    `json:"createdAt"`
	Signup      model.Signup `json:"signup"`
}

// Workflow sends the push, then the mail. They are separate activities so a
// mail retry never re-sends the push, and a push that fails does not stop
// the mail (the owner still learns about the user).
func Workflow(ctx workflow.Context, in *Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	pushErr := workflow.ExecuteActivity(ctx, PushActivityName, in).Get(ctx, nil)
	if err := workflow.ExecuteActivity(ctx, MailActivityName, in).Get(ctx, nil); err != nil {
		return fmt.Errorf("new user mail: %w", err)
	}
	if pushErr != nil {
		return fmt.Errorf("new user push: %w", pushErr)
	}
	return nil
}

// Register registers the workflow and both activities on the waiter's worker.
func Register(w worker.Worker, a *Activities) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in *Input) error { return a.Push(ctx, in) },
		activity.RegisterOptions{Name: PushActivityName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in *Input) error { return a.Mail(ctx, in) },
		activity.RegisterOptions{Name: MailActivityName})
}
