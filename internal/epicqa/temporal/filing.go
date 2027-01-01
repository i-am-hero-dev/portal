package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/tenant"
)

// Names of the filing of a round's findings, on the waiter's main task queue.
const (
	FileName     = "epicqa.file"
	linkActivity = "epicqa.file_link"
	fileActivity = "epicqa.file_write"
)

// FileInput names the round.
type FileInput struct {
	TenantID string `json:"tenantID"`
	RoundID  string `json:"roundID"`
}

// fileID is one workflow per round: a start while it runs changes nothing.
func fileID(in FileInput) string { return "epic-qa-file-" + in.TenantID + "-" + in.RoundID }

// FileWorkflow files the round: first it links what exists, then it writes in batches as
// long as the epic is as the round saw it. A record that keeps failing ends the run with
// the error; the scan starts it again.
func FileWorkflow(ctx workflow.Context, in FileInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, NonRetryableErrorTypes: []string{errInput}},
	})
	var step filing.Step
	if err := workflow.ExecuteActivity(ctx, linkActivity, in).Get(ctx, &step); err != nil {
		return err
	}
	for step.Pending > 0 && step.Changed == "" {
		if err := workflow.ExecuteActivity(ctx, fileActivity, in).Get(ctx, &step); err != nil {
			return err
		}
	}
	return nil
}

const errInput = "epicqa.bad_input"

// Filing runs the steps of the filing workflow.
type Filing struct{ Filer *filing.Filer }

// Link is filing.Filer.Link in the tenant of the round.
func (a *Filing) Link(ctx context.Context, in FileInput) (filing.Step, error) {
	ctx, id, err := roundOf(ctx, in)
	if err != nil {
		return filing.Step{}, err
	}
	return a.Filer.Link(ctx, id)
}

// Write is filing.Filer.Write in the tenant of the round.
func (a *Filing) Write(ctx context.Context, in FileInput) (filing.Step, error) {
	ctx, id, err := roundOf(ctx, in)
	if err != nil {
		return filing.Step{}, err
	}
	return a.Filer.Write(ctx, id)
}

func roundOf(ctx context.Context, in FileInput) (context.Context, bson.ObjectID, error) {
	id, err := bson.ObjectIDFromHex(in.RoundID)
	if err != nil || in.TenantID == "" {
		return ctx, id, temporal.NewNonRetryableApplicationError("no round or tenant", errInput, err)
	}
	return tenant.Set(ctx, in.TenantID), id, nil
}

// Executor starts a workflow; client.Client is one.
type Executor interface {
	ExecuteWorkflow(ctx context.Context, options client.StartWorkflowOptions, workflow any, args ...any) (client.WorkflowRun, error)
}

// FileStarter starts the filing of a round. A round whose filing runs is not started again;
// one whose filing ended, also with a failure, is.
type FileStarter struct {
	TC    Executor
	Queue string
	// On is EPIC_QA_ENABLED: while it is false nothing starts and the records wait.
	On bool
}

// Start starts the filing of the round of the tenant.
func (s *FileStarter) Start(ctx context.Context, tenantID string, roundID bson.ObjectID) error {
	if s == nil || !s.On {
		return nil
	}
	in := FileInput{TenantID: tenantID, RoundID: roundID.Hex()}
	_, err := s.TC.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: fileID(in), TaskQueue: s.Queue}, FileName, in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		return fmt.Errorf("start the filing of the QA round %s: %w", in.RoundID, err)
	}
	return nil
}

// refileLimit is how many waiting rounds one scan starts; the next scan takes the rest.
const refileLimit = 100

// Refile starts the filing of the rounds whose records wait, of every tenant.
type Refile struct {
	Waiting func(ctx context.Context, limit int) ([]model.Round, error)
	Start   Starts
}

// Starts starts the filing of a round; FileStarter is one.
type Starts interface {
	Start(ctx context.Context, tenantID string, roundID bson.ObjectID) error
	Enabled() bool
}

// Enabled is EPIC_QA_ENABLED.
func (s *FileStarter) Enabled() bool { return s != nil && s.On }

// Run starts each; a round that fails to start holds up no other.
func (r *Refile) Run(ctx context.Context) error {
	if r == nil || r.Start == nil || !r.Start.Enabled() {
		return nil
	}
	rounds, err := r.Waiting(ctx, refileLimit)
	if err != nil {
		return err
	}
	var errs []error
	for i := range rounds {
		errs = append(errs, r.Start.Start(ctx, rounds[i].TenantID, rounds[i].ID))
	}
	return errors.Join(errs...)
}
