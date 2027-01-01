// Package proto is the wire format between the hub and a runner machine:
// paths and JSON bodies. Hub handlers and the `iamhero` CLI both use it, so
// one spelling covers both ends; it imports nothing heavy (no fiber, no
// database), which keeps the CLI binary small.
package proto

import (
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/release"
)

// Paths the runner calls.
const (
	PathPair     = "/api/runner/pair"
	PathPairPoll = "/api/runner/pair/poll"
	PathHello    = "/api/runner/v1/hello"
	// APIPrefix is every route that takes a runner token.
	APIPrefix = "/api/runner/v1/"
)

// PairRequest is the body of POST PathPair.
type PairRequest struct {
	Name string `json:"name"`
	Host string `json:"host"`
}

// PairResponse tells the machine what to show and how to poll.
type PairResponse struct {
	Code string `json:"code"`
	// Secret is only for the machine: it collects the token with it.
	Secret    string `json:"secret"`
	URL       string `json:"url"`
	ExpiresIn int    `json:"expiresIn"`
	Interval  int    `json:"interval"`
}

// PollRequest is the body of POST PathPairPoll.
type PollRequest struct {
	Secret string `json:"secret"`
}

// PollResponse is the pairing state; Token only on the approved answer.
type PollResponse struct {
	State    string `json:"state"`
	Token    string `json:"token,omitempty"`
	RunnerID string `json:"runnerID,omitempty"`
	Name     string `json:"name,omitempty"`
}

// ReviewTreePrefix and the id of a review name the worktree of that review.
const ReviewTreePrefix = "iamhero-review-"

// ReviewTree is the folder for the worktree of a review in an open session.
func ReviewTree(reviewID string) string { return "/tmp/" + ReviewTreePrefix + reviewID }

// Hello is the body of POST PathHello: the runner's status.
type Hello = model.Status

// HelloResponse confirms who the runner is.
type HelloResponse struct {
	DirectUploads bool   `json:"direct_uploads,omitempty"`
	RunnerID      string `json:"runnerID"`
	Name          string `json:"name"`
	// Protocol is the hub's model.ProtocolVersion (0 from an older hub).
	Protocol int `json:"protocol,omitempty"`
	// Remove asks the runner to remove these run folders.
	Remove     []model.RemoveRequest `json:"remove,omitempty"`
	SetDefault string                `json:"setDefault,omitempty"` // make this profile the default login (once)
	// Closed maps the task keys of the reported folders that are done or
	// cancelled to that status, for the daily sweep.
	Closed map[string]string `json:"closed,omitempty"`
	// PRs maps task keys of the reported folders to "closed": every PR of the
	// task was closed without a merge. Merged has the merged PRs of the others.
	PRs    map[string]string         `json:"prs,omitempty"`
	Merged map[string][]MergedBranch `json:"merged,omitempty"`
	// EndedReviews are the reported reviews (Status.ReviewTrees) that do not go on any
	// more: the runner removes their worktrees.
	EndedReviews []string `json:"endedReviews,omitempty"`
	// Update is a newer runner release for this machine's platform, nil
	// when there is none. The runner checks its signature before using it.
	Update *release.Update `json:"update,omitempty"`
}

// LeaseRequest is the body of PathLease. An older runner sends none of it.
type LeaseRequest struct {
	// CodexOnly: the free places are kept for Codex sessions. An older hub ignores it.
	CodexOnly bool `json:"codexOnly,omitempty"`
}

// Run paths (runner token). Lease is a long poll: 200 with a run, or 204
// when none came within the wait.
const (
	PathLease = "/api/runner/v1/lease"
	// PathReportFmt takes a heartbeat (same state) or an event (new state).
	PathReportFmt = "/api/runner/v1/runs/%s/report"
)

// LeaseWaitSeconds is how long the hub holds a lease call open.
const LeaseWaitSeconds = 25

// Run is a leased run as the runner sees it.
type Run struct {
	LeaseEpoch int64  `json:"leaseEpoch,omitempty"`
	ID         string `json:"id"`
	TaskKey    string `json:"taskKey"`
	Mode       string `json:"mode"`
	// Pipeline is the auto run's pipeline (name@vN), refused when unknown; "" = model.DefaultPipeline.
	Pipeline string `json:"pipeline,omitempty"`
	// Repos are owner/name of the repos to prepare; empty = scratch folder.
	Repos []string `json:"repos,omitempty"`
	// NotCloned are the Repos this runner could not clone for a review; the hub never sends it.
	NotCloned    []string `json:"-"`
	NotClonedWhy []error  `json:"-"` // one error for each of NotCloned; the hub never sends it
	// AgreedFile holds ReviewAgreed when that is too long for a prompt; the hub never sends it.
	AgreedFile string `json:"-"`
	// ReviewBase is the default branch's commit when ReviewCommit is not on that
	// branch: the head of a pull request. The runner finds it, the hub never sends it.
	ReviewBase string `json:"-"`
	// ReviewFix is what the task changed since the commit of ReviewEarlier, "" when
	// that is not known. The runner reads it from the clone; the hub never sends it.
	ReviewFix string `json:"-"`
	// ReviewFiles are the files that ReviewCommit changes, nil when not known; the hub never sends them.
	ReviewFiles       []string    `json:"-"`
	ReviewResolved    string      `json:"-"` // how its merges resolved conflicts, read the same way
	ReviewOwnResolved string      `json:"-"` // that of ReviewCommit alone, one merge of several
	ReviewFixOmitted  bool        `json:"-"` // ReviewFix lists commits: their diff is too long
	ReviewScope       ReviewScope `json:"-"` // the whole change, for the prompt
	ReviewPast        PastAnswer  `json:"-"` // what the prompt of this start has from PathPastPointsFmt
	// TaskData snapshots the description and acceptance scenarios for Codex.
	TaskData string       `json:"taskData,omitempty"`
	Goal     *SessionGoal `json:"goal,omitempty"`  // what a hosted Claude session works toward from its start
	Title    string       `json:"title,omitempty"` // the task title (PR title)
	// MCPToken is the run's task-scoped iamhero MCP token (auto runs): for the agent only, never written to disk.
	MCPToken string `json:"mcpToken,omitempty"`
	// EndpointBase / EndpointKey: the project's model endpoint (auto runs);
	// empty = use the runner host's own endpoint.
	EndpointBase  string           `json:"endpointBase,omitempty"`
	EndpointKey   string           `json:"endpointKey,omitempty"`
	ResumeSession string           `json:"resumeSession,omitempty"` // a hands-on run continues this Claude session
	Repair        *model.RepairRun `json:"repair,omitempty"`        // what a conflict-repair run repairs; nil for any other
	TakeOver      bool             `json:"takeOver,omitempty"`      // continue an auto run in its clone folder
	HostedCopy    bool             `json:"hostedCopy,omitempty"`    // of a hosted session that worked in a copy of the repos
	Start         *Start           `json:"start,omitempty"`
	Profile       string           `json:"profile,omitempty"` // Claude login to start on (a reported name); "" = default
	// Secrets are the project's run secrets sealed for this runner's key.
	// Each entry maps a name to a base64 NaCl box blob. Only the runner can open
	// them; it opens the ones its recipes `needs` for this run.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Template is the task's owner-set template: tag; empty = run.yaml, then the repo's stack.
	Template string `json:"template,omitempty"`
	// Skills are skill names: the runner adds the repo
	// i-am-hero-dev/skill-<name> of each to the run.
	Skills []string `json:"skills,omitempty"`
	// Merged are the task's merged pull requests, squash merges included.
	Merged []MergedBranch `json:"merged,omitempty"`
	// TierNote is the hub's line about the task's tiers; it goes into the prompt as given.
	TierNote  string `json:"tierNote,omitempty"`
	TierTests string `json:"tierTests,omitempty"` // none, command or "": $IAMHERO_TIER_TESTS of the verify commands
	// ReadFirst is the hub's text about what to read before the work; "" from an older hub.
	ReadFirst string `json:"readFirst,omitempty"`
	// From that template, names only: run secrets the agent gets, hosts it may reach.
	AgentSecrets    []string     `json:"agentSecrets,omitempty"`
	AgentHosts      []string     `json:"agentHosts,omitempty"`
	Danger          bool         `json:"danger,omitempty"`          // allow every tool call; sandbox only
	Review          *ReviewJob   `json:"review,omitempty"`          // this run only reviews a commit
	QA              *model.QAJob `json:"qa,omitempty"`              // this run walks its epic for QA
	ReviewTasks     []string     `json:"reviewTasks,omitempty"`     // this run reviews its epic: the subtasks to judge
	ReviewCommit    string       `json:"reviewCommit,omitempty"`    // or this commit of its own task, which ReviewTasks then names
	ReviewModel     string       `json:"reviewModel,omitempty"`     // the Claude model that reviews it, "" = Codex
	ReviewBrief     string       `json:"reviewBrief,omitempty"`     // what to look at in ReviewCommit beside the usual
	ReviewMeasure   bool         `json:"reviewMeasure,omitempty"`   // only what ReviewBrief asks: the code has its ok
	ReviewBriefNote bool         `json:"reviewBriefNote,omitempty"` // ReviewBrief holds only while unmerged
	// ReviewEarlier is the back that the review of ReviewCommit follows up on.
	ReviewEarlier *model.EarlierBack `json:"reviewEarlier,omitempty"`
	ReviewRound   int                `json:"reviewRound,omitempty"` // which review of the task this is; 0 = not known
	// ReviewAgreed are the settled decisions of the task, for the review of ReviewCommit.
	ReviewAgreed []model.AgreedDecision `json:"reviewAgreed,omitempty"`
	Decision     string                 `json:"decision,omitempty"`     // or it answers this decision comment of its own task and judges nothing
	ReviewReport string                 `json:"reviewReport,omitempty"` // or it reviews this hand-over of its own task, which has no commit
	Reading      string                 `json:"reading,omitempty"`      // or it reads the text of its own task before anybody works on it
	Orchestrator bool                   `json:"orchestrator,omitempty"` // it orchestrates a project: no tool but iamhero's
	Rules        string                 `json:"rules,omitempty"`        // the system prompt of an orchestrator; see CommandRequest.Rules
	// Stay: the session goes on after its turn and waits for the next message,
	// see CommandIdle. An older runner does not know it and ends the session.
	Stay bool `json:"stay,omitempty"`
}

// PathFileFmt: POST the raw bytes of one result file of a scratch auto run;
// ?name=<file name>. 201 attached, 422 skipped (the reason is recorded on
// the run either way).
const PathFileFmt = "/api/runner/v1/runs/%s/files"

// MaxRunFiles is how many result files one run may attach.
const MaxRunFiles = 10

// PathShotFmt: POST the raw PNG of one screenshot of the browser check
// , ?name=<view>.png; for any live auto run of the runner.
const PathShotFmt = "/api/runner/v1/runs/%s/shots"

// MaxRunShots is how many browser-check screenshots one run may attach
// (3 pages x 2 widths x 2 themes).
const MaxRunShots = 12

// Run log. PathLogFmt: POST a chunk of the run's output as
// text/plain (the runner masked secrets in it already); ?replace=1 sets the
// whole tail instead of appending (a terminal snapshot of a hands-on run).
// 204 stored, 413 over MaxLogChunk, 429 over the per-run rate, 404 not the
// runner's live run.
const (
	PathLogFmt = "/api/runner/v1/runs/%s/log"
	// MaxLogChunk is the largest body of one log POST, in bytes.
	MaxLogChunk = 32 << 10
)

// Delivery paths (runner token), per run and repo.
const (
	// PathPushTokenFmt: POST → a one-hour App token that can push to and
	// open PRs on that repo only. 403 when the App has no access.
	PathPushTokenFmt = "/api/runner/v1/runs/%s/push-token" //nolint:gosec // a URL path, not a credential
	// PathPullTokenFmt: POST → the same, read only (mirror fetches).
	PathPullTokenFmt = "/api/runner/v1/runs/%s/pull-token" //nolint:gosec // a URL path, not a credential
	// PathOpenPRFmt: POST → the hub opens the PR as the App.
	PathOpenPRFmt = "/api/runner/v1/runs/%s/open-pr"
	// PathDeliveryFmt: POST → the runner records how the branch left
	// (gh PR, or the "needs PR" reason).
	PathDeliveryFmt = "/api/runner/v1/runs/%s/delivery"
)

// PathRepoAccess: POST {repo} → whether the App can deliver to it, for
// the doctor.
const PathRepoAccess = "/api/runner/v1/repo-access"

// RepoAccess answers PathRepoAccess.
type RepoAccess struct {
	App    bool   `json:"app"`
	Reason string `json:"reason,omitempty"`
}

// RepoRequest names a repo of the run.
type RepoRequest struct {
	Repo string `json:"repo"`
}

// PushToken is a repo-scoped App token.
type PushToken struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expiresAt"`
}

// OpenPRRequest asks the hub to open head → base as the App.
type OpenPRRequest struct {
	Repo string `json:"repo"`
	Head string `json:"head"`
	Base string `json:"base"`
}
