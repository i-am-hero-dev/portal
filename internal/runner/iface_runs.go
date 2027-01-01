package runner

import (
	"context"
	"time"

	taskmodel "iamhero.dev/internal/task/model"

	"go.mongodb.org/mongo-driver/v2/bson"

	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// Run errors.
var (
	ErrRunNotFound  = errx.NotFound("run not found")
	ErrRunLive      = errx.Conflict("this task already has a run going")
	ErrTaskClaimed  = errx.Conflict("this task is claimed by another session")
	ErrNoWorkflows  = errx.Internal("runs need Temporal, which is not connected")
	ErrBadRunReport = errx.Validation("unknown run state, or a field is too long")
	// ErrSessionStarting: the runner has not opened the session's command list.
	ErrSessionStarting = errx.Conflict("The agent is starting. Nothing was sent. Send it again in a few seconds.")
)

// RunStorage persists runs ("agent_runs").
type RunStorage interface {
	HostedStopDue(context.Context, *model.Run) (bool, error)
	StopHostedTask(context.Context, string, bson.ObjectID) (*model.Run, error)
	ReconcileHostedStop(context.Context, *model.Run) (*model.Run, error)
	// EndIgnoredStop asks the runner to end the process of a task stop whose
	// interrupt is still unanswered after model.InterruptLimit.
	EndIgnoredStop(ctx context.Context, r *model.Run, now time.Time) (bool, error)
	SetIfOffline(context.Context, *model.Run, bson.D) (bool, error)
	ExpireKeeper(context.Context, *model.Run, time.Time) (bool, error)
	Create(ctx context.Context, r *model.Run) error
	Get(ctx context.Context, tenantID string, id bson.ObjectID) (*model.Run, error)
	// ListByTask leaves out the reviews of a commit, which EndedReviews returns.
	ListByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error)
	// EndedReviews returns the newest runs (limit 0: all) that reviewed this commit to
	// their end. One that is live or was stopped is not among them.
	EndedReviews(ctx context.Context, taskID bson.ObjectID, sha string, limit int64) ([]*model.Run, error)
	// ReportRuns is EndedReviews for the reviews of a hand-over without a commit.
	ReportRuns(ctx context.Context, taskID, report bson.ObjectID, limit int64) ([]*model.Run, error)
	// LoginLimit returns the run that found the login at its usage limit, nil for none.
	LoginLimit(ctx context.Context, l model.Login, now time.Time) (*model.Run, error)
	// EndLoginLimit ends the limits that ended runs found on the login before that time.
	EndLoginLimit(ctx context.Context, tenantID string, l model.Login, before, now time.Time) error
	// LimitWaits lists the tenant's runs that wait for the reset of a usage limit.
	LimitWaits(ctx context.Context) ([]*model.Run, error)
	// DecisionRuns returns only the runs that were to answer this decision comment. The cap counts
	// all of them, so its readers pass limit 0.
	DecisionRuns(ctx context.Context, taskID, commentID bson.ObjectID, limit int64) ([]*model.Run, error)
	// ReadingRuns returns only the runs that were to read this text of the task (taskmodel.Task.TextHash).
	ReadingRuns(ctx context.Context, taskID bson.ObjectID, hash string, limit int64) ([]*model.Run, error)
	// OpenedByHand reports whether an agent session of the task was already
	// opened by a take-over; a try that opened nothing does not count.
	OpenedByHand(ctx context.Context, tenantID string, taskID bson.ObjectID, session string) (bool, error)
	OldestQueued(ctx context.Context, tenantID, ownerID string, runnerID bson.ObjectID, modes, pipelines []string, danger, orchestrates bool, skip ...bson.ObjectID) (*model.Run, error)
	Lease(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, runnerName string, taskRound int, at time.Time) (*model.Run, error)
	UpdateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error)
	// ReportByRunner is UpdateByRunner for a report judged on seen: the write holds
	// only while the state and the keeper issue did not change since seen, else ErrRunMoved.
	ReportByRunner(ctx context.Context, seen *model.Run, runnerID bson.ObjectID, set bson.D) (*model.Run, error)
	SetIfLive(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error)
	// FailLive fails a live run; the reason names the silence of a stop that is stored then.
	FailLive(ctx context.Context, tenantID string, id bson.ObjectID, reason string, now time.Time) (bool, error)
	// StopLive asks the computer of a live run to end it, for a person.
	StopLive(ctx context.Context, tenantID string, id bson.ObjectID, now time.Time) (bool, error)
	// StopOverdue asks the same for an orchestrator run that takes too long
	// or gives no sign of life; it counts as timed out unless a person had stopped it.
	// False when what seen waited for has come since.
	StopOverdue(ctx context.Context, seen *model.Run, now time.Time) (bool, error)
	// CloseOverdue fails an orchestrator run whose stop, as seen, was not answered. False
	// when the run ended or its stop became another one since.
	CloseOverdue(ctx context.Context, seen *model.Run, reason string, now time.Time) (bool, error)
	// Set sets fields whatever the state (token state after the run ended).
	Set(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) error
	// KeepCause stores why a review of a commit gave no verdict, also as the reason of
	// the run, and returns the cause that is stored: the first one stays.
	KeepCause(ctx context.Context, tenantID string, id bson.ObjectID, cause string) (string, error)
	// MarkNoVerdict stores that a hosted review ended without a verdict, only while that
	// is not stored: false when another call was first. The time of the end is at, or the
	// one of the database when the mark is written, if that is later. No time for a zero at.
	MarkNoVerdict(ctx context.Context, tenantID string, id bson.ObjectID, at time.Time) (bool, error)
	// Push appends value to the array field of a run of tenantID.
	Push(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error
	// RequeueIfUnconfirmed requeues only a still unconfirmed lease of runnerID.
	RequeueIfUnconfirmed(ctx context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, epoch int64, set bson.D) (bool, error)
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
	// longer waiting or the transition was already claimed.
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
	// Number is proto.Report.Number.
	Number        int64  `json:"number,omitempty"`
	KeeperIssue   string `json:"keeperIssue,omitempty"`
	KeeperSession bool   `json:"keeperSession,omitempty"`
	State         string
	SessionID     string
	VerdictCode   string // proto.Report.VerdictCode
	Folder        string
	ExitCode      *int
	Error         string
	// Step is where an auto run is: "agent try 2", "verify try
	// 2 · errors 9 → 5", "push". "" keeps the last one.
	Step string
	// Steps replaces the stored step list when not empty.
	Steps []model.RunStep
	// LimitUntil is proto.Report.LimitUntil.
	LimitUntil *time.Time
	// Past is proto.Report.Past.
	Past *model.PastPoints
	// ReviewFiles is proto.Report.ReviewFiles.
	ReviewFiles []string
}

// RunService starts runs for the owner and serves them to runners.
type RunService interface {
	// LimitWaits lists the runs that wait for the reset of a usage limit.
	LimitWaits(ctx context.Context) ([]*model.Run, error)
	// StartTest queues a dummy run of the task.
	StartTest(ctx context.Context, taskID string) (*model.Run, error)
	// StartAuto queues an agent run in a sandbox.
	StartAuto(ctx context.Context, taskID string) (*model.Run, error)
	// StartOn queues a run in mode, pinned to a runner when pin is set
	// (the machine chosen on the task page).
	// profile is the Claude login of a hands-on start ("" = the runner's
	// default).
	// danger is danger mode as picked for this start.
	StartOn(ctx context.Context, taskID, mode string, pin *bson.ObjectID, profile string, danger model.DangerChoice) (*model.Run, error)
	// StartPipeline queues an agent run on the named pipeline, over the
	// task's tag and the project's default.
	StartPipeline(ctx context.Context, taskID string, pin *bson.ObjectID, pipeline string) (*model.Run, error)
	// TakeOver continues an auto run's session by hand in herdr,
	// on the Claude login profile ("" = the runner's default); profileRunner
	// is the machine the login was picked on, which must be the machine of
	// the agent run.
	TakeOver(ctx context.Context, taskID, runID, profile, profileRunner string) (*model.Run, error)
	// StartHandsOn queues an interactive run in herdr.
	StartHandsOn(ctx context.Context, taskID string) (*model.Run, error)
	// Resume queues a hands-on run that continues the session of runID on
	// the same machine.
	Resume(ctx context.Context, taskID, runID string, ownPage bool) (*model.Run, error)
	// AttachFile attaches a result file of the runner's scratch auto run.
	AttachFile(ctx context.Context, r *model.Runner, runID, name string, data []byte) error
	// Review posts the runner's review of a check@v1 run on its task; back
	// moves a task in review to todo.
	Review(ctx context.Context, r *model.Runner, runID string, rv *taskmodel.Review) error
	// QAResult ends the QA round that the runner's own live run walked.
	QAResult(ctx context.Context, r *model.Runner, runID string, res *qamodel.Result) error
	// PastPoints are findings of earlier reviews of other tasks on the files that the
	// runner's own live review reads, one line each.
	PastPoints(ctx context.Context, r *model.Runner, runID string, q *proto.PastPointsRequest) (*proto.PastPointsReply, error)
	// AttachShot attaches one browser-check screenshot of the runner's own
	// live auto run to its task.
	AttachShot(ctx context.Context, r *model.Runner, runID, name string, data []byte) error
	// RefuseFile records on the run why a result file was refused before its
	// direct upload started, and returns the refusal.
	RefuseFile(ctx context.Context, r *model.Run, name string, cause error) error
	// Waiting lists the tenant's runs waiting for the owner.
	Waiting(ctx context.Context) ([]*model.Run, error)
	// Handover moves the run's task to review after delivery. noCommits: only
	// when its agent reported a result; else the run says why it did not.
	Handover(ctx context.Context, r *model.Runner, runID string, noCommits bool) error
	// Stop asks the run to stop: a queued run is cancelled at once, a
	// leased one learns it from the next heartbeat reply. The run must be a
	// run of taskID, and the task must be one the caller may see.
	Stop(ctx context.Context, taskID, runID string) error
	ListByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Run, error)
	// TaskFacts loads the task once and says what the runs line needs: see
	// TaskFacts.
	TaskFacts(ctx context.Context, taskID bson.ObjectID) (TaskFacts, error)
	// Lease waits up to wait for the next run of the runner's tenant; with
	// codexOnly for the next Codex session.
	Lease(ctx context.Context, r *model.Runner, wait time.Duration, codexOnly bool) (*model.Run, error)
	// Relaunch returns a session's run with new credentials, for a retry.
	Relaunch(ctx context.Context, r *model.Runner, runID string) (*model.Run, error)
	// Report applies a runner's heartbeat/event and returns the run (its
	// CancelRequested is the reply to the runner).
	Report(ctx context.Context, r *model.Runner, runID string, rep *Report) (*model.Run, error)

	// EndedRuns returns those of runIDs that are over and belong to the runner.
	EndedRuns(ctx context.Context, r *model.Runner, runIDs []string) ([]string, error)
	// EndRunner fails the live runs of a revoked runner and revokes their
	// MCP tokens.
	EndRunner(ctx context.Context, runnerID bson.ObjectID) error

	// Branch delivery, all scoped to the runner's own run and
	// one of its repos.
	PushToken(ctx context.Context, r *model.Runner, runID, repo string) (string, time.Time, error)
	// PullToken can only read the repo: mirror fetches.
	PullToken(ctx context.Context, r *model.Runner, runID, repo string) (string, time.Time, error)
	OpenPR(ctx context.Context, r *model.Runner, runID, repo, head, base string) (*model.Delivery, error)
	Deliver(ctx context.Context, r *model.Runner, runID string, d *model.Delivery) error
	// AppAccess says whether the App could deliver to repo for the
	// runner's tenant (doctor); reason when not.
	AppAccess(ctx context.Context, r *model.Runner, repo string) (bool, string)
}

// TaskFacts is what the task page's runs line shows about the task.
type TaskFacts struct {
	// ProjectID is the task's project, for the project's run defaults.
	ProjectID bson.ObjectID
	// ForAgent: the task carries the agent context, so the page offers a run
	// at all.
	ForAgent bool
	// PRs are the PRs that exist for the task, as "owner/name branch" (a
	// "needs PR" flag hides once its PR appears).
	PRs []string
	// Source says where the task came from when that is outside the owner's
	// own hand (a meeting, an email, a GitHub issue...): "" for a task the
	// owner wrote. The Run button shows it so the owner sees whose words the
	// agent is about to act on.
	Source string
	// Pipeline is what the task itself asks for (its tag or its status);
	// "" = the project's default pipeline.
	Pipeline string
	// Check: the task's pipeline tag is the read-only check, so the Run
	// button says "Review" and its runs cannot be taken over. A bad pipeline
	// tag reads as false; starting the run reports that error.
	Check bool
}
