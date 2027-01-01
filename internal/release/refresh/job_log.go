package refresh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/joblog"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names registered on the waiter's main task queue.
const (
	LogWorkflowName   = "release.read_log"
	readLogActivity   = "release.read_job_log"
	logUnreadActivity = "release.job_log_unread"
)

// maxLog is how much of a log is read; the rest is not looked at.
const maxLog = 64 << 20

// LogWorkflow stores what failed in a job, or that its log could not be read.
func LogWorkflow(ctx workflow.Context, in release.JobLog) error { //nolint:gocritic // the input of a workflow is a value
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 8},
	})
	if err := workflow.ExecuteActivity(ctx, readLogActivity, in).Get(ctx, nil); err != nil {
		workflow.GetLogger(ctx).Warn("release: log of a failed job not read", "repo", in.Repo, "job", in.Job, "error", err)
		return workflow.ExecuteActivity(ctx, logUnreadActivity, in).Get(ctx, nil)
	}
	return nil
}

// ReadLog reads the log of a job and stores what failed in it.
func (a *Activity) ReadLog(ctx context.Context, in release.JobLog) error { //nolint:gocritic // the input of an activity is a value
	body, err := a.Logs.JobLog(ctx, in.TenantID, in.ProjectID, in.Repo, in.Job)
	if errors.Is(err, release.ErrNoLog) {
		return temporal.NewNonRetryableApplicationError("no log", "NoLog", err)
	}
	if err != nil {
		return retryLater(err)
	}
	defer body.Close() //nolint:errcheck // read-only body
	part := &io.LimitedReader{R: body, N: maxLog}
	found, err := joblog.Parse(part)
	if err != nil {
		return fmt.Errorf("read the log of job %d: %w", in.Job, err)
	}
	if part.N == 0 && len(found.Failures) == 0 {
		return temporal.NewNonRetryableApplicationError("the log is too long, and its start names no failure", "TooLong", nil)
	}
	return a.logRead(ctx, &in, &model.Step{Log: model.LogRead, Failures: found.Failures, More: found.More})
}

// LogUnread stores that the log could not be read.
func (a *Activity) LogUnread(ctx context.Context, in release.JobLog) error { //nolint:gocritic // the input of an activity is a value
	return a.logRead(ctx, &in, &model.Step{Log: model.LogUnread})
}

func (a *Activity) logRead(ctx context.Context, in *release.JobLog, st *model.Step) error {
	ctx = tenant.Set(ctx, in.TenantID)
	st.ProjectID, st.SHA, st.Name, st.At = in.ProjectID, in.SHA, in.Name, in.At
	if err := a.Steps.LogRead(ctx, st, utc.Now()); err != nil {
		return err
	}
	if a.Changed != nil { // also when the write was made by a try whose answer was lost
		a.Changed(ctx, in.TenantID, in.ProjectID)
	}
	return nil
}

// ReadLog starts the read of a log. One job of a project is read once.
func (s *Starter) ReadLog(ctx context.Context, in *release.JobLog) error {
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "release-log-" + in.ProjectID.Hex() + "-" + strconv.FormatInt(in.Job, 10), TaskQueue: s.queue,
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, WorkflowExecutionErrorWhenAlreadyStarted: true,
		WorkflowExecutionTimeout: 3 * time.Hour, // GitHub can ask to wait for an hour
	}, LogWorkflowName, *in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		return fmt.Errorf("start the read of the log of job %d: %w", in.Job, err)
	}
	return nil
}
