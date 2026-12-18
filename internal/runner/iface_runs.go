package runner

import (
	"context"
	"time"

	taskmodel "iamhero.dev/internal/task/model"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Run errors.
var (
	ErrRunNotFound  = errx.NotFound("run not found")
	ErrRunLive      = errx.Conflict("this task already has a run going")
	ErrTaskClaimed  = errx.Conflict("this task is claimed by another session")
	ErrNoWorkflows  = errx.Internal("runs need Temporal, which is not connected")
	ErrBadRunReport = errx.Validation("unknown run state, or a field is too long")
)

// RunStorage persists runs ("agent_runs").
type RunStorage interface {
	Create(ctx context.Context, r *model.Run) error
	Get(ctx context.Context, tenantID string, id bson.ObjectID) (*model.Run, error)
	ListByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error)
	OldestQueued(ctx context.Context, tenantID string, runnerID bson.ObjectID, modes, pipelines []string) (*model.Run, error)
	Lease(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, runnerName string, at time.Time) (*model.Run, error)
	UpdateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error)
	SetIfLive(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error)
	// Set sets fields whatever the state (token state after the run ended).
	Set(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) error
	// Push appends value to the array field of a run of tenantID.
	Push(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error
	// RequeueIfUnconfirmed requeues only a still unconfirmed lease of runnerID.
	RequeueIfUnconfirmed(ctx context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, set bson.D) (bool, error)
	// SetIfQueued sets fields only while the run is still queued.
	SetIfQueued(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error)
	// ReplaceInList replaces the first entry equal to old in the list field.
	ReplaceInList(ctx context.Context, tenantID string, id bson.ObjectID, field, old, replacement string) error
	// PushCapped appends while the list is shorter than limit (atomic).
	PushCapped(ctx context.Context, tenantID string, id bson.ObjectID, field, value string, limit int) (bool, error)
	// Pull removes a value from a list field.
	Pull(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error
	// ClaimWaitingPush marks the run's current waiting transition as pushed
	// and reports whether this call made the mark: false when the run is no
	// longer waiting or the transition was already claimed (HERO-235).
	ClaimWaitingPush(ctx context.Context, tenantID string, id bson.ObjectID) (bool, error)
	// ReleaseWaitingPush undoes a claim whose push could not be sent, so a
	// retry may claim it again.
	ReleaseWaitingPush(ctx context.Context, tenantID string, id bson.ObjectID) error
	// Waiting lists the session tenant's runs waiting for the owner.
	Waiting(ctx context.Context) ([]*model.Run, error)
	// LiveByRunner lists the session tenant's live runs leased by runnerID.
	LiveByRunner(ctx context.Context, runnerID bson.ObjectID) ([]*model.Run, error)
	EnsureIndexes(ctx context.Context) error
}

// Workflows starts and signals the run workflows (Temporal in the hub).
type Workflows interface {
	StartRun(ctx context.Context, r *model.Run) error
	// Signal tells the workflow the run changed (state = the new state).
	Signal(ctx context.Context, r *model.Run) error
}

// Report is what a runner says about its run (heartbeat or event).
type Report struct {
	State     string
	SessionID string
	Folder    string
	ExitCode  *int
	Error     string
	// Step is where an auto run is (HERO-285): "agent try 2", "verify try
	// 2 · errors 9 → 5", "push". "" keeps the last one.
	Step string
	// Steps replaces the stored step list when not empty.
	Steps []model.RunStep
}

// RunService starts runs for the owner and serves them to runners.
type RunService interface {
	// StartTest queues a dummy run of the task (HERO-156 "Run (test)").
	StartTest(ctx context.Context, taskID string) (*model.Run, error)
	// StartAuto queues an agent run in a sandbox (HERO-158).
	StartAuto(ctx context.Context, taskID string) (*model.Run, error)
	// StartOn queues a run in mode, pinned to a runner when pin is set
	// (the machine chosen on the task page, HERO-160).
	// profile is the Claude login of a hands-on start ("" = the runner's
	// default).
	StartOn(ctx context.Context, taskID, mode string, pin *bson.ObjectID, profile string) (*model.Run, error)
	// TakeOver continues an auto run's session by hand in herdr (HERO-206),
	// on the Claude login profile ("" = the runner's default); profileRunner
	// is the machine the login was picked on, which must be the machine of
	// the agent run.
	TakeOver(ctx context.Context, taskID, runID, profile, profileRunner string) (*model.Run, error)
	// StartHandsOn queues an interactive run in herdr (HERO-159).
	StartHandsOn(ctx context.Context, taskID string) (*model.Run, error)
	// Resume queues a hands-on run that continues the session of runID on
	// the same machine.
	Resume(ctx context.Context, taskID, runID string) (*model.Run, error)
	// AttachFile attaches a result file of the runner's scratch auto run.
	AttachFile(ctx context.Context, r *model.Runner, runID, name string, data []byte) error
	// Review posts the runner's review of a check@v1 run on its task; back
	// moves a task in review to todo.
	Review(ctx context.Context, r *model.Runner, runID string, rv *taskmodel.Review) error
	// AttachShot attaches one browser-check screenshot of the runner's own
	// live auto run to its task (HERO-303).
	AttachShot(ctx context.Context, r *model.Runner, runID, name string, data []byte) error
	// Waiting lists the tenant's runs waiting for the owner (HERO-160).
	Waiting(ctx context.Context) ([]*model.Run, error)
	// Handover moves the run's task to review after delivery.
	Handover(ctx context.Context, r *model.Runner, runID string) error
	// Stop asks the run to stop: a queued run is cancelled at once, a
	// leased one learns it from the next heartbeat reply. The run must be a
	// run of taskID, and the task must be one the caller may see (HERO-215).
	Stop(ctx context.Context, taskID, runID string) error
	ListByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Run, error)
	// TaskView says whether the task carries the agent context (the page
	// offers a run at all, HERO-164) and which PRs exist for it, as
	// "owner/name branch" (a "needs PR" flag hides once its PR appears,
	// HERO-170).
	TaskView(ctx context.Context, taskID bson.ObjectID) (forAgent bool, prs []string, err error)
	// TaskSource says where the task came from when that is outside the
	// owner's own hand (a meeting, an email, a GitHub issue...): "" for a
	// task the owner wrote. The Run button shows it so the owner sees whose
	// words the agent is about to act on (HERO-263).
	TaskSource(ctx context.Context, taskID bson.ObjectID) (string, error)
	// IsCheckTask: the task's pipeline tag is the read-only check, so the
	// Run button says "Review" and its runs cannot be taken over.
	IsCheckTask(ctx context.Context, taskID bson.ObjectID) (bool, error)
	// Lease waits up to wait for the next run of the runner's tenant.
	Lease(ctx context.Context, r *model.Runner, wait time.Duration) (*model.Run, error)
	// Report applies a runner's heartbeat/event and returns the run (its
	// CancelRequested is the reply to the runner).
	Report(ctx context.Context, r *model.Runner, runID string, rep *Report) (*model.Run, error)

	// EndRunner fails the live runs of a revoked runner and revokes their
	// MCP tokens (HERO-165).
	EndRunner(ctx context.Context, runnerID bson.ObjectID) error

	// Branch delivery (HERO-170), all scoped to the runner's own run and
	// one of its repos.
	PushToken(ctx context.Context, r *model.Runner, runID, repo string) (string, time.Time, error)
	// PullToken can only read the repo: mirror fetches (HERO-213).
	PullToken(ctx context.Context, r *model.Runner, runID, repo string) (string, time.Time, error)
	OpenPR(ctx context.Context, r *model.Runner, runID, repo, head, base string) (*model.Delivery, error)
	Deliver(ctx context.Context, r *model.Runner, runID string, d *model.Delivery) error
	// AppAccess says whether the App could deliver to repo for the
	// runner's tenant (doctor); reason when not.
	AppAccess(ctx context.Context, r *model.Runner, repo string) (bool, string)
}
