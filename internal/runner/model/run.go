package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/pkg/secretmark"
)

// Run states, in the order a run normally goes through them.
const (
	// RunQueued: asked for, no machine has taken it yet.
	RunQueued = "queued"
	// RunPreparing: a runner leased it and is setting up the folder.
	RunPreparing = "preparing"
	// RunRunning: the agent (or the test command) is working.
	RunRunning = "running"
	// RunWaiting: the agent is blocked on the owner ("waiting for you").
	RunWaiting = "waiting"
	// RunExited: the work stopped; the runner is cleaning up.
	RunExited = "exited"
	// RunCleaned: the folder is gone; the run is over.
	RunCleaned = "cleaned"
	// RunFailed: ended by a deadline or a refusal (Reason says which).
	RunFailed = "failed"
	// RunOffline keeps the task reserved on the keeper’s machine.
	RunOffline = "runner offline"
	// RunCancelled: stopped by the owner before any machine took it.
	RunCancelled = "cancelled"
)

// Run modes: "test" is a dummy `sleep 30`; "auto" is an agent
// in a container; hands-on runs in herdr.
const (
	ModeTest = "test"
	ModeAuto = "auto"
	// ModeHandsOn: interactive Claude in herdr on the owner's machine,
	// with the owner's own Claude login.
	ModeHandsOn = "hands-on"
)

// LiveStates are the states of a run that is not over: a task has at most
// one live run in a lane (Run.Lane).
var LiveStates = []string{RunQueued, RunPreparing, RunRunning, RunWaiting, RunExited, RunOffline}

// IsLive reports whether state is one of LiveStates.
func IsLive(state string) bool {
	for _, s := range LiveStates {
		if s == state {
			return true
		}
	}
	return false
}

// RunnerStates are the states a runner may report for its own run. It can
// never set queued, failed or cancelled: those belong to the hub.
var RunnerStates = []string{RunPreparing, RunRunning, RunWaiting, RunExited, RunCleaned}

// ReadoptionTimeout is measured from the last accepted heartbeat.
const ReadoptionTimeout = 90 * time.Second

// Run is one attempt to work on a task on one of the owner's machines.
// Stored in "agent_runs"; the run's Temporal workflow ("run-<id>") watches
// its deadlines.
type Run struct {
	KeeperIssue string `bson:"keeperIssue,omitempty" json:"keeperIssue,omitempty"`
	// KeeperRetries counts continued losses, so a later one is announced again.
	KeeperRetries int          `bson:"keeperRetries,omitempty" json:"keeperRetries,omitempty"`
	Hosted        HostedState  `bson:"hosted,omitempty" json:"-"`
	Goal          *SessionGoal `bson:"goal,omitempty" json:"-"`
	// LeaseEpoch is the hub grant, independent of the keeper attach epoch.
	LeaseEpoch int64 `bson:"leaseEpoch,omitempty" json:"leaseEpoch,omitempty"`
	// Rank is the place of a queued run in line, set when it is made and not changed after.
	// Low is 0, so it is always stored: a run without the field is from before.
	Rank int `bson:"rank" json:"-"`
	// SessionHigh survives TTL deletion so readers can distinguish an expired log from an empty one.
	SessionLow    int64         `bson:"sessionLow,omitempty" json:"-"`
	SessionHigh   int64         `bson:"sessionHigh,omitempty" json:"-"`
	KeeperSession bool          `bson:"keeperSession,omitempty" json:"keeperSession,omitempty"`
	ID            bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID      string        `bson:"tenantID"      json:"-"`
	// OwnerID is the person whose machines may take the run; empty on old runs.
	OwnerID string        `bson:"ownerID,omitempty" json:"-"`
	Others  bool          `bson:"-" json:"-"` // set by SeenBy: the viewer is not the owner
	TaskID  bson.ObjectID `bson:"taskID"        json:"taskID"`
	TaskKey string        `bson:"taskKey"       json:"taskKey"`
	// TaskData snapshots the description and acceptance scenarios for Codex.
	TaskData string `bson:"taskData,omitempty" json:"-"`
	// Title is the task title when queued: the PR title.
	Title string `bson:"title,omitempty" json:"title,omitempty"`
	Mode  string `bson:"mode"          json:"mode"`
	// Pipeline is the auto run's pipeline (name@vN), recorded when the run
	// is made; "" on older runs means DefaultPipeline (see PipelineOf).
	Pipeline string     `bson:"pipeline,omitempty" json:"pipeline,omitempty"`
	Repair   *RepairRun `bson:"repair,omitempty" json:"repair,omitempty"` // of a conflict-repair run only
	// Repos are the task's repo: tags when the run was queued; empty = a scratch folder.
	Repos []string `bson:"repos,omitempty" json:"repos,omitempty"`
	// RepoFromDefault: Repos is the project's default repo, not a repo: tag
	// of the task; the runs line says "(project default)".
	RepoFromDefault bool `bson:"repoFromDefault,omitempty" json:"repoFromDefault,omitempty"`
	// Template is the task's owner-set template: tag when queued;
	// it picks the runner's verify template over run.yaml and the stack.
	Template string `bson:"template,omitempty" json:"template,omitempty"`
	// Skills are the task's skill: names when queued: the runner
	// adds each skill repo to the run and checks the result with it.
	Skills []string `bson:"skills,omitempty" json:"skills,omitempty"`
	// The template as it was when queued: the run line shows it,
	// and the lease hands the agent exactly these secrets and hosts even if
	// the template changes meanwhile.
	TemplateVersion int      `bson:"templateVersion,omitempty" json:"templateVersion,omitempty"`
	TemplateLevel   string   `bson:"templateLevel,omitempty"   json:"templateLevel,omitempty"`
	TemplateSecrets []string `bson:"templateSecrets,omitempty" json:"templateSecrets,omitempty"`
	TemplateHosts   []string `bson:"templateHosts,omitempty"   json:"templateHosts,omitempty"`
	// TierNote is the one line about the task's tier the agent's prompt
	// carries, built when the run was queued.
	TierNote string `bson:"tierNote,omitempty" json:"tierNote,omitempty"`
	// TierTests is who runs the tests of the change (tasktier.Effective.TestsScope).
	TierTests string `bson:"tierTests,omitempty" json:"tierTests,omitempty"`
	// ReadFirst tells the agent what to read before it starts; empty for a run
	// that does not do the task (a review), built when the run was queued.
	ReadFirst string `bson:"readFirst,omitempty" json:"-"`
	// Step is where an auto run is: agent try, verify try with
	// the error history, push. Written by the runner, shown on the run line.
	Step string `bson:"step,omitempty" json:"step,omitempty"`
	// Steps are the pipeline's node passes (run_steps.go); empty from a runner that sends only Step.
	Steps []RunStep `bson:"steps,omitempty" json:"steps,omitempty"`
	// Scheduled: queued by a repeating task or a scheduled message, not by a person.
	Scheduled bool   `bson:"scheduled,omitempty" json:"scheduled,omitempty"`
	State     string `bson:"state"         json:"state"`
	Moves     int64  `bson:"moves,omitempty" json:"-"` // counts the changes of State and KeeperIssue by reports and retries
	// LastReport is the number of the newest report that was applied; 0 = the runner sends none.
	LastReport int64 `bson:"lastReport,omitempty" json:"-"`
	// Lane lets a run be live next to the task's main one ("" = the main lane).
	Lane string `bson:"lane,omitempty" json:"-"`
	// Review is set on a run that only reviews one commit (ReviewPipeline).
	Review       *ReviewJob    `bson:"review,omitempty" json:"review,omitempty"`
	ReviewTasks  []string      `bson:"reviewTasks,omitempty" json:"reviewTasks,omitempty"` // the subtasks an epic review judges
	CommitReview *CommitReview `bson:"reviewCommit,omitempty" json:"-"`                    // it judges its own task: one commit of it
	QA           *QAJob        `bson:"qa,omitempty" json:"-"`                              // it walks its epic (QAPipeline)
	// ReviewOf is the project whose day budget pays for this automatic review; zero on older runs.
	ReviewOf      bson.ObjectID `bson:"reviewOf,omitempty" json:"-"`
	Orchestration `bson:",inline"`
	LoginQueue    `bson:",inline"`
	Limit         *LimitWait `bson:"limit,omitempty" json:"-"` // the last stop at a usage limit
	// Live mirrors IsLive(State); storage keeps it in step on every state
	// change. It exists for the unique "one live run per task and lane" index (a
	// partial index cannot filter with $in).
	Live bool `bson:"live" json:"-"`
	// RunnerID / RunnerName: the machine that leased it (empty while queued).
	RunnerID   *bson.ObjectID `bson:"runnerID,omitempty"   json:"runnerID,omitempty"`
	RunnerName string         `bson:"runnerName,omitempty" json:"runnerName,omitempty"`
	// SessionID is the agent session (known before the agent starts).
	SessionID string `bson:"sessionID,omitempty" json:"sessionID,omitempty"`
	// Folder is the run folder on the machine.
	Folder   string `bson:"folder,omitempty"   json:"folder,omitempty"`
	ExitCode *int   `bson:"exitCode,omitempty" json:"exitCode,omitempty"`
	// Reason says why a run failed or was refused.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// TaskRound: Task.Round when the run was leased; nil: leased before it was kept.
	TaskRound *int `bson:"taskRound,omitempty" json:"-"`
	// TokenState / TokenExpiresAt describe the run's task-scoped MCP token.
	// "" = none (test runs get none).
	TokenState     string     `bson:"tokenState,omitempty"     json:"tokenState,omitempty"`
	TokenExpiresAt *time.Time `bson:"tokenExpiresAt,omitempty" json:"tokenExpiresAt,omitempty"`
	// MCPToken: the plain token, only on the lease or heartbeat reply that hands it out; never stored.
	MCPToken string `bson:"-" json:"-"`
	// EndpointBase / EndpointKey are the project's model endpoint, only on
	// the lease reply of an auto run (never stored on the run).
	EndpointBase string `bson:"-" json:"-"`
	EndpointKey  string `bson:"-" json:"-"`
	ReviewRound  int    `bson:"-" json:"-"` // the review round of the task a checker reads in, on its lease only; 0 = not known
	// ResumeSession: a hands-on run that continues this Claude session
	// (`--resume`); PinnedRunnerID: only that runner may lease it, because
	// the session file lives on its machine.
	ResumeSession  string         `bson:"resumeSession,omitempty"  json:"resumeSession,omitempty"`
	PinnedRunnerID *bson.ObjectID `bson:"pinnedRunnerID,omitempty" json:"-"`
	// TakeOver: a hands-on run that continues an auto run's session in its
	// own clone folder; ResumeSession is that session.
	TakeOver bool      `bson:"takeOver,omitempty" json:"takeOver,omitempty"`
	Start    *RunStart `bson:"start,omitempty" json:"-"` // set when a scheduled message started the run
	// OpenedByHand: this take-over did open its session (it was reported
	// running). A session id alone does not say so: the runner reports it
	// while it still prepares.
	OpenedByHand bool `bson:"openedByHand,omitempty" json:"-"`
	// Profile is the Claude login (profile name on the runner) a hands-on
	// run starts on, picked for this one start; "" = the runner's default
	// login. On an auto run it is the login a take-over queued while the
	// run was live will use.
	Profile string `bson:"profile,omitempty" json:"profile,omitempty"`
	// HadSecrets: the lease handed this run sealed run secrets.
	// The agent may then have written a secret into the task, so outbound
	// webhooks of the task carry ids only from then on.
	HadSecrets bool `bson:"hadSecrets,omitempty" json:"-"`
	// TakeOverAfter: the owner pressed Take over while this auto run was
	// live; it is stopping, and the hub queues the take-over when the
	// runner reports it cleaned.
	TakeOverAfter bool `bson:"takeOverAfter,omitempty" json:"-"`
	// TakeOverBy asked for it; it opens on their computer. Also on the hands-on run.
	TakeOverBy string `bson:"takeOverBy,omitempty" json:"-"`
	// ClaimFrom..ClaimTo is when the resumed run lived: a claim on the task
	// taken in that window is the resumed session's own, so it does not
	// block the resume; any other claim does.
	ClaimFrom *time.Time `bson:"claimFrom,omitempty" json:"-"`
	ClaimTo   *time.Time `bson:"claimTo,omitempty"   json:"-"`
	// WaitingAt is when the run last went to waiting; PushedWaitingAt is the
	// WaitingAt a "waiting for you" push was already claimed for. Equal = that
	// transition was announced; a later waiting transition sets a new
	// WaitingAt and so earns one more push.
	WaitingAt       *time.Time `bson:"waitingAt,omitempty"       json:"-"`
	PushedWaitingAt *time.Time `bson:"pushedWaitingAt,omitempty" json:"-"`
	// Confirmed: the runner that leased the run reported on it at least
	// once. A lease that stays unconfirmed went to a runner that died while
	// taking it (e.g. a restart during the long poll) and is requeued.
	Confirmed bool `bson:"confirmed" json:"-"`
	// ExecAt is when the hub allowed the runner to start the agent of a run that must ask
	// first (a conflict repair); nil before or for other runs.
	ExecAt *time.Time `bson:"execAt,omitempty" json:"-"`
	// Files are result files of a scratch auto run attached to the task;
	// FilesSkipped says which were not, and why.
	Files        []string `bson:"files,omitempty"        json:"files,omitempty"`
	FilesSkipped []string `bson:"filesSkipped,omitempty" json:"filesSkipped,omitempty"`
	// Shots are the browser check's screenshots attached to the task.
	Shots []string `bson:"shots,omitempty" json:"shots,omitempty"`
	// HandedOver is set when the runner moved the task to review.
	HandedOver bool `bson:"handedOver,omitempty" json:"handedOver,omitempty"`
	// Deliveries: one per repo whose branch had new commits.
	Deliveries []Delivery `bson:"deliveries,omitempty" json:"deliveries,omitempty"`
	// Approvals and ApprovalLog: open tool requests and the decisions made.
	Approvals   ApprovalSlot     `bson:"sessionApprovals,omitempty" json:"-"`
	ApprovalLog []ApprovalRecord `bson:"approvalLog,omitempty" json:"-"`
	// SecretMarks recognise the credentials the lease handed out, so the hub
	// can mask them in what the runner sends. The values are not in them.
	SecretMarks []secretmark.Mark `bson:"secretMarks,omitempty" json:"-"`
	TaskStop    bool              `bson:"taskStop,omitempty" json:"-"`
	TaskStopAt  *time.Time        `bson:"taskStopAt,omitempty" json:"-"` // when it was asked for, see InterruptIgnored
	// StopFailures counts failed task stop checks in a row, see StopStuck.
	StopFailures int `bson:"stopFailures,omitempty" json:"-"`
	// CancelRequested is set by Stop; the runner learns it from the heartbeat reply.
	CancelRequested bool       `bson:"cancelRequested"      json:"cancelRequested"`
	CreatedAt       time.Time  `bson:"createdAt"            json:"createdAt"`
	UpdatedAt       time.Time  `bson:"updatedAt"            json:"updatedAt"`
	LastBeatAt      *time.Time `bson:"lastBeatAt,omitempty" json:"lastBeatAt,omitempty"`
	// Danger: every tool call is allowed and nobody is asked. DangerChoice is
	// what this start picked; its outcome is in Danger and ApprovalLog.
	Danger       bool         `bson:"danger,omitempty" json:"danger,omitempty"`
	DangerChoice DangerChoice `bson:"-" json:"-"`
}

// WorkflowID is the id of the run's Temporal workflow.
func (r *Run) WorkflowID() string { return "run-" + r.ID.Hex() }
