package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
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
	// RunCancelled: stopped by the owner before any machine took it.
	RunCancelled = "cancelled"
)

// Run modes: "test" is a dummy `sleep 30` (HERO-156); "auto" is an agent
// in a container (HERO-158); hands-on arrives with HERO-159.
const (
	ModeTest = "test"
	ModeAuto = "auto"
	// ModeHandsOn: interactive Claude in herdr on the owner's machine,
	// with the owner's own Claude login (HERO-159).
	ModeHandsOn = "hands-on"
)

// Token states of a run's MCP token (HERO-165), shown on the run, never
// the value.
const (
	TokenIssued  = "issued"
	TokenRevoked = "revoked"
)

// LiveStates are the states of a run that is not over: a task has at most
// one live run.
var LiveStates = []string{RunQueued, RunPreparing, RunRunning, RunWaiting, RunExited}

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

// StateRank orders the states a runner reports: preparing, then running or
// waiting (they swap freely while the work goes on), then exited, then
// cleaned. Any other state (queued, failed, cancelled) has no rank: -1.
func StateRank(state string) int {
	switch state {
	case RunPreparing:
		return 0
	case RunRunning, RunWaiting:
		return 1
	case RunExited:
		return 2
	case RunCleaned:
		return 3
	}
	return -1
}

// Run is one attempt to work on a task on one of the owner's machines.
// Stored in "agent_runs"; the run's Temporal workflow ("run-<id>") watches
// its deadlines.
type Run struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"-"`
	TaskID   bson.ObjectID `bson:"taskID"        json:"taskID"`
	TaskKey  string        `bson:"taskKey"       json:"taskKey"`
	// Title is the task title when queued: the PR title (HERO-170).
	Title string `bson:"title,omitempty" json:"title,omitempty"`
	Mode  string `bson:"mode"          json:"mode"`
	// Pipeline is the auto run's pipeline (name@vN), recorded when the run
	// is made; "" on older runs means DefaultPipeline (see PipelineOf).
	Pipeline string `bson:"pipeline,omitempty" json:"pipeline,omitempty"`
	// Repos are the task's repo: tags when the run was queued (HERO-164);
	// empty = the run works in a scratch folder.
	Repos []string `bson:"repos,omitempty" json:"repos,omitempty"`
	// RepoFromDefault: Repos is the project's default repo, not a repo: tag
	// of the task (HERO-183); the runs line says "(project default)".
	RepoFromDefault bool   `bson:"repoFromDefault,omitempty" json:"repoFromDefault,omitempty"`
	// Template is the task's owner-set template: tag when queued (HERO-286);
	// it picks the runner's verify template over run.yaml and the stack.
	Template string `bson:"template,omitempty" json:"template,omitempty"`
	// Skills are the task's skill: names when queued (HERO-314): the runner
	// adds each skill repo to the run and checks the result with it.
	Skills []string `bson:"skills,omitempty" json:"skills,omitempty"`
	// The template as it was when queued (HERO-286): the run line shows it,
	// and the lease hands the agent exactly these secrets and hosts even if
	// the template changes meanwhile.
	TemplateVersion int      `bson:"templateVersion,omitempty" json:"templateVersion,omitempty"`
	TemplateLevel   string   `bson:"templateLevel,omitempty"   json:"templateLevel,omitempty"`
	TemplateSecrets []string `bson:"templateSecrets,omitempty" json:"templateSecrets,omitempty"`
	TemplateHosts   []string `bson:"templateHosts,omitempty"   json:"templateHosts,omitempty"`
	// TierNote is the one line about the task's tier the agent's prompt
	// carries, built when the run was queued.
	TierNote string `bson:"tierNote,omitempty" json:"tierNote,omitempty"`
	// Step is where an auto run is (HERO-285): agent try, verify try with
	// the error history, push. Written by the runner, shown on the run line.
	Step string `bson:"step,omitempty" json:"step,omitempty"`
	// Steps are the pipeline's node passes as data (run_steps.go); empty
	// from a runner that sends only Step.
	Steps []RunStep `bson:"steps,omitempty" json:"steps,omitempty"`
	// Scheduled: queued by the schedule of a repeating task, not by a person.
	Scheduled bool `bson:"scheduled,omitempty" json:"scheduled,omitempty"`
	State           string `bson:"state"         json:"state"`
	// Live mirrors IsLive(State); storage keeps it in step on every state
	// change. It exists for the unique "one live run per task" index (a
	// partial index cannot filter with $in).
	Live bool `bson:"live" json:"-"`
	// RunnerID / RunnerName: the machine that leased it (empty while queued).
	RunnerID   *bson.ObjectID `bson:"runnerID,omitempty"   json:"runnerID,omitempty"`
	RunnerName string         `bson:"runnerName,omitempty" json:"runnerName,omitempty"`
	// SessionID is the agent session (known up front in HERO-158/159).
	SessionID string `bson:"sessionID,omitempty" json:"sessionID,omitempty"`
	// Folder is the run folder on the machine.
	Folder   string `bson:"folder,omitempty"   json:"folder,omitempty"`
	ExitCode *int   `bson:"exitCode,omitempty" json:"exitCode,omitempty"`
	// Reason says why a run failed or was refused.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// CancelRequested is set by Stop; the runner learns it from the
	// heartbeat reply and stops the work.
	// TokenState / TokenExpiresAt describe the run's task-scoped MCP token
	// (HERO-165); "" = none (test runs get none).
	TokenState     string     `bson:"tokenState,omitempty"     json:"tokenState,omitempty"`
	TokenExpiresAt *time.Time `bson:"tokenExpiresAt,omitempty" json:"tokenExpiresAt,omitempty"`
	// MCPToken is the plain token, only on the lease or heartbeat reply
	// that hands it out; never stored.
	MCPToken string `bson:"-" json:"-"`
	// EndpointBase / EndpointKey are the project's model endpoint, only on
	// the lease reply of an auto run (never stored on the run; HERO-158).
	EndpointBase string `bson:"-" json:"-"`
	EndpointKey  string `bson:"-" json:"-"`
	// ResumeSession: a hands-on run that continues this Claude session
	// (`--resume`); PinnedRunnerID: only that runner may lease it, because
	// the session file lives on its machine (HERO-159).
	ResumeSession  string         `bson:"resumeSession,omitempty"  json:"resumeSession,omitempty"`
	PinnedRunnerID *bson.ObjectID `bson:"pinnedRunnerID,omitempty" json:"-"`
	// TakeOver: a hands-on run that continues an auto run's session in its
	// own clone folder (HERO-206); ResumeSession is that session.
	TakeOver bool `bson:"takeOver,omitempty" json:"takeOver,omitempty"`
	// Profile is the Claude login (profile name on the runner) a hands-on
	// run starts on, picked for this one start; "" = the runner's default
	// login. On an auto run it is the login a take-over queued while the
	// run was live will use.
	Profile string `bson:"profile,omitempty" json:"profile,omitempty"`
	// HadSecrets: the lease handed this run sealed run secrets (HERO-267).
	// The agent may then have written a secret into the task, so outbound
	// webhooks of the task carry ids only from then on.
	HadSecrets bool `bson:"hadSecrets,omitempty" json:"-"`
	// TakeOverAfter: the owner pressed Take over while this auto run was
	// live; it is stopping, and the hub queues the take-over when the
	// runner reports it cleaned (HERO-224).
	TakeOverAfter bool `bson:"takeOverAfter,omitempty" json:"-"`
	// ClaimFrom..ClaimTo is when the resumed run lived: a claim on the task
	// taken in that window is the resumed session's own, so it does not
	// block the resume; any other claim does (HERO-159 review).
	ClaimFrom *time.Time `bson:"claimFrom,omitempty" json:"-"`
	ClaimTo   *time.Time `bson:"claimTo,omitempty"   json:"-"`
	// WaitingAt is when the run last went to waiting; PushedWaitingAt is the
	// WaitingAt a "waiting for you" push was already claimed for. Equal = that
	// transition was announced; a later waiting transition sets a new
	// WaitingAt and so earns one more push (HERO-235).
	WaitingAt       *time.Time `bson:"waitingAt,omitempty"       json:"-"`
	PushedWaitingAt *time.Time `bson:"pushedWaitingAt,omitempty" json:"-"`
	// Confirmed: the runner that leased the run reported on it at least
	// once. A lease that stays unconfirmed went to a runner that died while
	// taking it (e.g. a restart during the long poll) and is requeued
	// (HERO-180).
	Confirmed bool `bson:"confirmed" json:"-"`
	// Files are result files of a scratch auto run attached to the task;
	// FilesSkipped says which were not, and why (HERO-189).
	Files        []string `bson:"files,omitempty"        json:"files,omitempty"`
	FilesSkipped []string `bson:"filesSkipped,omitempty" json:"filesSkipped,omitempty"`
	// Shots are the browser check's screenshots attached to the task
	// (HERO-303), as stored there.
	Shots []string `bson:"shots,omitempty" json:"shots,omitempty"`
	// HandedOver is set when the runner moved the task to review.
	HandedOver bool `bson:"handedOver,omitempty" json:"handedOver,omitempty"`
	// Deliveries: one per repo whose branch had new commits (HERO-170).
	Deliveries      []Delivery `bson:"deliveries,omitempty" json:"deliveries,omitempty"`
	CancelRequested bool       `bson:"cancelRequested"      json:"cancelRequested"`
	CreatedAt       time.Time  `bson:"createdAt"            json:"createdAt"`
	UpdatedAt       time.Time  `bson:"updatedAt"            json:"updatedAt"`
	LastBeatAt      *time.Time `bson:"lastBeatAt,omitempty" json:"lastBeatAt,omitempty"`
}

// Delivery is how one repo's branch of a run left the machine (HERO-170):
// a pull request (who opened it and where), or why it could not.
type Delivery struct {
	Repo   string `bson:"repo"             json:"repo"`
	Branch string `bson:"branch"           json:"branch"`
	// By is "gh:<login>" (the runner's gh user) or "app:iamhero".
	By       string `bson:"by,omitempty"     json:"by,omitempty"`
	PRURL    string `bson:"prURL,omitempty"  json:"prURL,omitempty"`
	PRNumber int    `bson:"prNumber,omitempty" json:"prNumber,omitempty"`
	// NeedsPR is set when no way worked: the reason, shown on the task
	// until a pull request for the branch appears.
	NeedsPR string    `bson:"needsPR,omitempty" json:"needsPR,omitempty"`
	At      time.Time `bson:"at"               json:"at"`
}

// WorkflowID is the id of the run's Temporal workflow.
func (r *Run) WorkflowID() string { return "run-" + r.ID.Hex() }
