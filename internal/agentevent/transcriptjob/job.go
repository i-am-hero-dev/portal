// Package transcriptjob cleans uploaded session transcripts on the waiter: the
// upload request stores the body and starts the workflow, the activity
// redacts it and writes the transcript readers see.
package transcriptjob

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	Workflow = "agentevent.transcript.clean"
	Activity = "agentevent.transcript.clean.run"
)

// Input names one upload. Version is the hex of the upload's version.
type Input struct {
	TenantID  string `json:"tenantID"`
	OwnerID   string `json:"ownerID,omitempty"` // whose session it is; "" = the tenant's person
	SessionID string `json:"sessionID"`
	Version   string `json:"version"`
}

// Clean runs the activity. Redaction can take seconds on a long session and
// a database may be away for a moment, so the activity is retried; it is safe
// to run again (see service.Cleaner.Process).
func Clean(ctx workflow.Context, in Input) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 6, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(actx, Activity, in).Get(actx, nil)
}

// Processor cleans the stored upload of a session.
type Processor interface {
	Process(ctx context.Context, sessionID string, version bson.ObjectID) error
}

// Register registers the workflow and its activity on the waiter.
func Register(w worker.Worker, p Processor) {
	w.RegisterWorkflowWithOptions(Clean, workflow.RegisterOptions{Name: Workflow})
	w.RegisterActivityWithOptions(activityFunc(p), activity.RegisterOptions{Name: Activity})
}

// activityFunc is the activity: it puts the tenant and the owner on the context,
// because the storage under the cleaner filters by them, and hands the upload's version on.
func activityFunc(p Processor) func(context.Context, Input) error {
	return func(ctx context.Context, in Input) error {
		v, err := bson.ObjectIDFromHex(in.Version)
		if err != nil || in.TenantID == "" || in.SessionID == "" {
			// Nothing a retry can fix: end the activity for good.
			return temporal.NewNonRetryableApplicationError("bad transcript job input", "invalid", errx.Validation("bad transcript job input"))
		}
		return p.Process(actor.WithOwner(tenant.Set(ctx, in.TenantID), in.OwnerID), in.SessionID, v)
	}
}

// Starter starts the workflow from the hub.
type Starter struct {
	tc    client.Client
	queue string
}

var _ agentevent.TranscriptJobs = (*Starter)(nil)

// NewStarter builds a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// Start starts the cleaning of one upload. The workflow id holds the upload's
// version, so a repeated start of the same upload is the same workflow.
func (s *Starter) Start(ctx context.Context, job agentevent.TranscriptJob) error {
	in := Input{TenantID: job.TenantID, OwnerID: job.OwnerID, SessionID: job.SessionID, Version: job.Version.Hex()}
	opts := client.StartWorkflowOptions{ID: "agent-transcript-" + in.Version, TaskQueue: s.queue, WorkflowExecutionTimeout: time.Hour}
	if _, err := s.tc.ExecuteWorkflow(ctx, opts, Workflow, in); err != nil {
		return fmt.Errorf("start transcript clean workflow: %w", err)
	}
	return nil
}
