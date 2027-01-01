package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// SweepInput narrows a sweep to a repo of a project whose main moved on; empty = all.
type SweepInput struct {
	TenantID  string `json:"tenantID,omitempty"`
	ProjectID string `json:"projectID,omitempty"`
	Repo      string `json:"repo,omitempty"` // owner/name
}

const (
	sweepWorkflow = "automerge.sweep"
	sweepActivity = "automerge.sweep_once"
	sweepSchedule = "automerge-sweep"
	sweepEvery    = 5 * time.Minute
)

// Sweep has pull requests looked at whose state changed with no event of their own. A
// push to main starts one for its repo: GitHub tells nobody that a pull request conflicts
// now, so one without the ok is asked about a conflict and nothing else. A schedule starts one for all, for what no webhook told, such as
// a run of the checks that never came. It only asks for a look; the gate decides as after
// any event, but a task goes back only while its ok stands and nothing is on hold.
type Sweep struct {
	// Projects are those with auto-merge on, of all tenants.
	Projects func(ctx context.Context) ([]ProjectInput, error)
	Records  interface {
		WithOpenPRs(ctx context.Context, projectID bson.ObjectID) ([]model.Delivery, error)
	}
	Tasks interface {
		Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	// Reviews says whether an ok that counts stands on the head.
	Reviews interface {
		Approved(ctx context.Context, t *taskmodel.Task, repo, sha string) (bool, error)
	}
	Start interface {
		// Look has the head looked at now, whatever workflow of it is in a wait. pass names
		// the pass of the sweep.
		Look(ctx context.Context, req delivery.AutoMergeRequest, pass string) error
		// LookForConflict asks only whether the head conflicts with its base.
		LookForConflict(ctx context.Context, req delivery.AutoMergeRequest, pass string) error
	}
}

// Run asks for a look at each approved pull request of the tasks in review, after a push to
// main also for a conflict, and at each head with an unfinished build of the owner: its wake
// may be lost. What cannot be read or started does not stop the others.
func (s *Sweep) Run(ctx context.Context, in SweepInput) error {
	if in.Repo != "" {
		return s.project(systemCtx(ctx, in.TenantID), in.ProjectID, in.Repo)
	}
	projects, err := s.Projects(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, p := range projects {
		failed = append(failed, s.project(systemCtx(ctx, p.TenantID), p.ProjectID, ""))
	}
	return errors.Join(failed...)
}

func (s *Sweep) project(ctx context.Context, projectID, repo string) error {
	id, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return fmt.Errorf("project id %q: %w", projectID, err)
	}
	recs, err := s.Records.WithOpenPRs(ctx, id)
	if err != nil {
		return err
	}
	var failed []error
	for i := range recs {
		if terr := s.task(ctx, &recs[i], repo); terr != nil {
			failed = append(failed, fmt.Errorf("look at the pull requests of %s: %w", recs[i].TaskKey, terr))
		}
	}
	return errors.Join(failed...)
}

// heldLookAge is how old the last look at a held pull request may get.
const heldLookAge = time.Hour

func (s *Sweep) task(ctx context.Context, rec *model.Delivery, only string) error {
	pass := ""
	if activity.IsActivity(ctx) {
		pass = activity.GetInfo(ctx).WorkflowExecution.RunID
	}
	t, err := s.Tasks.Get(ctx, rec.TaskID)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return nil // deleted, its record stays
	}
	if err != nil {
		return err
	}
	var failed []error
	for _, pr := range rec.OwnPRs() {
		if only != "" && !strings.EqualFold(pr.Repo, only) {
			continue
		}
		repo := strings.ToLower(pr.Repo)
		build := rec.Unfinished(repo, pr.Number, pr.HeadSHA, utc.Now())
		// A held pull request is looked at only for its build, and after a push, which may
		// change what that build is: the hold stops the merge.
		_, unbuilt := pr.BuildOpen()
		unbuilt = unbuilt || pr.BuildUnknown()
		// A look after a push can be lost, and the build it should have found with it.
		g := pr.GateNow()
		unbuilt = unbuilt || g == nil || utc.Now().Sub(g.At) > heldLookAge
		req := delivery.AutoMergeRequest{
			TenantID: tenant.Get(ctx), ProjectID: rec.ProjectID, TaskID: rec.TaskID, TaskKey: rec.TaskKey,
			Repo: repo, PR: pr.Number, SHA: pr.HeadSHA,
		}
		// The gate does not look at a held task, and GitHub tells nobody of a conflict.
		if t.AwaitsMergeOf(repo, pr.Number) && pr.Hold() == nil {
			failed = append(failed, s.Start.LookForConflict(ctx, req, pass))
		}
		if !build && (t.Status != taskmodel.StatusReview || pr.Hold() != nil && !unbuilt && only == "") { // also a task on hold
			continue
		}
		ok, aerr := build, error(nil) // the build's own look reads the ok
		if !build {
			ok, aerr = s.Reviews.Approved(ctx, t, repo, pr.HeadSHA)
		}
		switch {
		case aerr != nil:
		case ok:
			aerr = s.Start.Look(ctx, req, pass)
		case only != "":
			aerr = s.Start.LookForConflict(ctx, req, pass)
		}
		failed = append(failed, aerr)
	}
	return errors.Join(failed...)
}

// SweepWorkflow runs one pass.
func SweepWorkflow(ctx workflow.Context, in SweepInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, sweepActivity, in).Get(ctx, nil)
}

// Register registers the sweep.
func (s *Sweep) Register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: sweepWorkflow})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: sweepActivity})
}

// BaseMoved has the approved pull requests of the repo looked at after a push to its
// default branch, in the background. The id is of the commit: a push that is delivered
// twice joins the first, and the next push is not lost in one that still runs.
func (s *Starter) BaseMoved(ctx context.Context, projectID bson.ObjectID, repo, sha string) error {
	on, err := s.enabled(ctx, projectID)
	if err != nil {
		return fmt.Errorf("read auto-merge setting: %w", err)
	}
	if !on {
		return nil
	}
	in := SweepInput{TenantID: tenant.MustGet(ctx), ProjectID: projectID.Hex(), Repo: strings.ToLower(repo)}
	opts := client.StartWorkflowOptions{
		ID: fmt.Sprintf("automerge-base-%s-%s-%s", in.ProjectID, in.Repo, sha), TaskQueue: s.queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}
	if _, err = s.tc.ExecuteWorkflow(ctx, opts, sweepWorkflow, in); err != nil {
		return fmt.Errorf("start the look after a push to the default branch: %w", err)
	}
	return nil
}

// EnsureSweep creates the schedule once; overlapping runs are skipped.
func EnsureSweep(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepSchedule, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: sweepSchedule + "-run", Workflow: sweepWorkflow, Args: []any{SweepInput{}}, TaskQueue: queue, WorkflowExecutionTimeout: sweepEvery,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of the auto-merge sweep: %w", err)
	}
	return nil
}
