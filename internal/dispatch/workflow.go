package dispatch

import (
	"context"
	"crypto/sha256"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/agentmsg"
)

const (
	planActivity   = "dispatch.plan"
	sendActivity   = "dispatch.send"
	finishActivity = "dispatch.finish"
)

// Plan reuses the dispatcher loop, but its sender records proposals without
// touching storage. Temporal records the completed plan before any delivery.
func (s *Service) Plan(ctx context.Context, instruction string, project bson.ObjectID) (*Result, error) {
	copy := *s
	copy.cfg.Sender = proposalSender{}
	return copy.Dispatch(ctx, instruction, project)
}

type proposalSender struct{}

func (proposalSender) SendToSession(_ context.Context, sessionID, text, _ string) (*agentmsg.Message, error) {
	return &agentmsg.Message{SessionID: sessionID, Text: text}, nil
}

type OnceSender interface {
	SendToSessionOnce(context.Context, bson.ObjectID, string, string, string) (*agentmsg.Message, error)
}

type delivery struct {
	Input   Input
	Message Sent
	Index   int
}

func messageID(jobID bson.ObjectID, index int) bson.ObjectID {
	// Each workflow output slot has a stable globally unique message key.
	digest := sha256.Sum256(append(jobID[:], byte(index)))
	return bson.ObjectID(digest[:12])
}

//nolint:gocritic // Temporal passes a workflow its input by value.
func runDispatch(ctx workflow.Context, in Input) error {
	planCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	var plan Result
	err := workflow.ExecuteActivity(planCtx, planActivity, in).Get(planCtx, &plan)

	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 8 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	result, state := Result{Reply: plan.Reply}, Completed
	if err != nil {
		result.Reply, state = "The dispatcher could not plan this instruction.", Failed
	} else {
		for i, message := range plan.Sent {
			if err := workflow.ExecuteActivity(ctx, sendActivity, delivery{Input: in, Index: i, Message: message}).Get(ctx, nil); err != nil {
				state = Failed
				result.Reply = "Some messages could not be queued. Only confirmed deliveries are listed."
				continue
			}
			result.Sent = append(result.Sent, message)
		}
	}
	return workflow.ExecuteActivity(ctx, finishActivity, in, state, result).Get(ctx, nil)
}

func Register(w worker.Worker, planner *Service, sender OnceSender, jobs *Jobs) {
	w.RegisterWorkflowWithOptions(runDispatch, workflow.RegisterOptions{Name: workflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (*Result, error) { //nolint:gocritic // same for an activity
		return planner.Plan(in.context(ctx), in.Instruction, in.Project)
	}, activity.RegisterOptions{Name: planActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, d delivery) error {
		_, err := sender.SendToSessionOnce(d.Input.context(ctx), messageID(d.Input.ID, d.Index), d.Message.SessionID, d.Message.Text, SenderName)
		return err
	}, activity.RegisterOptions{Name: sendActivity})
	w.RegisterActivityWithOptions(jobs.finish, activity.RegisterOptions{Name: finishActivity})
}
