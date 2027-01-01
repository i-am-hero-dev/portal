package automerge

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

	"iamhero.dev/pkg/tenant"
)

const (
	projectWorkflow = "automerge.project"
	projectActivity = "automerge.judge_open"
)

// ProjectInput names a project that turned auto-merge on.
type ProjectInput struct {
	TenantID  string `json:"tenantID"`
	ProjectID string `json:"projectID"`
}

// Project has all open pull requests of the project judged in the background.
// Every call is a run of its own: one that goes on may have read the setting
// before this change of it.
func (s *Starter) Project(ctx context.Context, projectID bson.ObjectID) error {
	in := ProjectInput{TenantID: tenant.MustGet(ctx), ProjectID: projectID.Hex()}
	opts := client.StartWorkflowOptions{ID: "automerge-project-" + in.ProjectID + "-" + bson.NewObjectID().Hex(), TaskQueue: s.queue}
	if _, err := s.tc.ExecuteWorkflow(ctx, opts, projectWorkflow, in); err != nil {
		return fmt.Errorf("start the auto-merge of the project: %w", err)
	}
	return nil
}

// ProjectWorkflow starts the auto-merge of each open pull request.
func ProjectWorkflow(ctx workflow.Context, in ProjectInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(ctx, projectActivity, in).Get(ctx, nil)
}

// RegisterProject registers the workflow and its activity.
func RegisterProject(w worker.Worker, o *OpenPRs) {
	w.RegisterWorkflowWithOptions(ProjectWorkflow, workflow.RegisterOptions{Name: projectWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context, in ProjectInput) error {
		id, err := bson.ObjectIDFromHex(in.ProjectID)
		if err != nil || in.TenantID == "" {
			return temporal.NewNonRetryableApplicationError("bad project input", "BadInput", err)
		}
		return o.Project(systemCtx(ctx, in.TenantID), id)
	}, activity.RegisterOptions{Name: projectActivity})
}
