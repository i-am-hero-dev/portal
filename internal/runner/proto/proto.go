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

// Hello is the body of POST PathHello: the runner's status.
type Hello = model.Status

// HelloResponse confirms who the runner is.
type HelloResponse struct {
	RunnerID string `json:"runnerID"`
	Name     string `json:"name"`
	// Protocol is the hub's model.ProtocolVersion (0 from an older hub): the
	// runner's doctor compares it with its own and warns when it is older.
	Protocol int `json:"protocol,omitempty"`
	// Remove asks the runner to remove these run folders (HERO-178).
	Remove     []model.RemoveRequest `json:"remove,omitempty"`
	SetDefault string                `json:"setDefault,omitempty"` // make this profile the default login (once)
	// Closed maps the task keys of the reported folders that are done or
	// cancelled to that status, for the daily sweep (HERO-168).
	Closed map[string]string `json:"closed,omitempty"`
	// PRs maps task keys of the reported folders to "merged" (a PR of the
	// task was merged, also squash or rebase) or "closed" (closed without a
	// merge), as GitHub told the hub (HERO-168 review).
	PRs map[string]string `json:"prs,omitempty"`
	// Update is a newer runner release for this machine's platform, nil
	// when there is none. The runner checks its signature before using it.
	Update *release.Update `json:"update,omitempty"`
}

// Run paths (runner token). Lease is a long poll: 200 with a run, or 204
// when none came within the wait.
const (
	PathLease = "/api/runner/v1/lease"
	// PathReport is /api/runner/v1/runs/<id>/report: a heartbeat (same
	// state) or an event (new state).
	PathReportFmt = "/api/runner/v1/runs/%s/report"
)

// LeaseWaitSeconds is how long the hub holds a lease call open.
const LeaseWaitSeconds = 25

// Run is a leased run as the runner sees it.
type Run struct {
	ID      string `json:"id"`
	TaskKey string `json:"taskKey"`
	Mode    string `json:"mode"`
	// Pipeline is the auto run's pipeline (name@vN); the runner refuses one
	// it does not have. "" = model.DefaultPipeline (older hubs).
	Pipeline string `json:"pipeline,omitempty"`
	// Repos are owner/name of the repos to prepare; empty = scratch folder.
	Repos []string `json:"repos,omitempty"`
	// Title is the task title (PR title).
	Title string `json:"title,omitempty"`
	// MCPToken is the run's task-scoped iamhero MCP token (auto runs,
	// HERO-165): for the agent only, never written to disk.
	MCPToken string `json:"mcpToken,omitempty"`
	// EndpointBase / EndpointKey: the project's model endpoint (auto runs);
	// empty = use the runner host's own endpoint.
	EndpointBase string `json:"endpointBase,omitempty"`
	EndpointKey  string `json:"endpointKey,omitempty"`
	// ResumeSession: a hands-on run continues this Claude session.
	ResumeSession string `json:"resumeSession,omitempty"`
	// TakeOver: continue an auto run in its clone folder (HERO-206).
	TakeOver bool   `json:"takeOver,omitempty"`
	Profile  string `json:"profile,omitempty"` // Claude login to start on (a reported name); "" = default
	// Secrets are the project's run secrets sealed for this runner's key
	// (HERO-166): name → base64 NaCl box blob. Only the runner can open
	// them; it opens the ones its recipes `needs` for this run.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Template is the task's owner-set template: tag (HERO-286); empty =
	// run.yaml, then the repo's stack.
	Template string `json:"template,omitempty"`
	// Skills are skill names (HERO-314): the runner adds the repo
	// i-am-hero-dev/skill-<name> of each to the run.
	Skills []string `json:"skills,omitempty"`
	// AgentSecrets and AgentHosts come from that template (HERO-286): the
	// run secrets the agent gets as environment variables, and the hosts
	// added to its network allow-list. Names and hosts only.
	// TierNote is one line, built by the hub from the task's tier set, that
	// the agent's prompt carries; the runner adds it as given.
	TierNote     string   `json:"tierNote,omitempty"`
	AgentSecrets []string `json:"agentSecrets,omitempty"`
	AgentHosts   []string `json:"agentHosts,omitempty"`
}

// PathFileFmt: POST the raw bytes of one result file of a scratch auto run;
// ?name=<file name>. 201 attached, 422 skipped (the reason is recorded on
// the run either way). HERO-189.
const PathFileFmt = "/api/runner/v1/runs/%s/files"

// MaxRunFiles is how many result files one run may attach.
const MaxRunFiles = 10

// PathShotFmt: POST the raw PNG of one screenshot of the browser check
// (HERO-303), ?name=<view>.png; for any live auto run of the runner.
const PathShotFmt = "/api/runner/v1/runs/%s/shots"

// MaxRunShots is how many browser-check screenshots one run may attach
// (3 pages x 2 widths x 2 themes).
const MaxRunShots = 12

// Run log (HERO-167). PathLogFmt: POST a chunk of the run's output as
// text/plain (the runner masked secrets in it already); ?replace=1 sets the
// whole tail instead of appending (a terminal snapshot of a hands-on run).
// 204 stored, 413 over MaxLogChunk, 429 over the per-run rate, 404 not the
// runner's live run.
const (
	PathLogFmt = "/api/runner/v1/runs/%s/log"
	// MaxLogChunk is the largest body of one log POST, in bytes.
	MaxLogChunk = 32 << 10
)

// PathHandoverFmt: POST → the hub moves the run's task to review, after
// the runner delivered the branch (HERO-158).
const PathHandoverFmt = "/api/runner/v1/runs/%s/handover"

// PathReviewFmt: POST a RunReview → the hub stores it on the run's task as
// a review comment; verdict back moves a task in review to todo (check@v1).
const PathReviewFmt = "/api/runner/v1/runs/%s/review"

// RunReview is the runner's independent review of a check@v1 run.
type RunReview struct {
	Verdict    string           `json:"verdict"` // ok or back
	Summary    string           `json:"summary"`
	Points     []RunReviewPoint `json:"points,omitempty"`
	Checked    []string         `json:"checked,omitempty"`
	NotChecked []string         `json:"notChecked,omitempty"`
}

// RunReviewPoint is one finding: severity blocker, should or nit.
type RunReviewPoint struct {
	Severity string `json:"severity"`
	Where    string `json:"where,omitempty"`
	What     string `json:"what"`
}

// Delivery paths (runner token), per run and repo (HERO-170).
const (
	// PathPushTokenFmt: POST → a one-hour App token that can push to and
	// open PRs on that repo only. 403 when the App has no access.
	PathPushTokenFmt = "/api/runner/v1/runs/%s/push-token" //nolint:gosec // a URL path, not a credential
	// PathPullTokenFmt: POST → the same, read only (mirror fetches, HERO-213).
	PathPullTokenFmt = "/api/runner/v1/runs/%s/pull-token" //nolint:gosec // a URL path, not a credential
	// PathOpenPRFmt: POST → the hub opens the PR as the App.
	PathOpenPRFmt = "/api/runner/v1/runs/%s/open-pr"
	// PathDeliveryFmt: POST → the runner records how the branch left
	// (gh PR, or the "needs PR" reason).
	PathDeliveryFmt = "/api/runner/v1/runs/%s/delivery"
)

// PathRepoAccess: POST {repo} → whether the App can deliver to it, for
// the doctor (HERO-170).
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

// Delivery is the outcome for one repo of a run.
type Delivery struct {
	Repo     string `json:"repo"`
	Branch   string `json:"branch"`
	By       string `json:"by,omitempty"`
	PRURL    string `json:"prURL,omitempty"`
	PRNumber int    `json:"prNumber,omitempty"`
	NeedsPR  string `json:"needsPR,omitempty"`
}

// Report is the body of a report: the run's state as the runner sees it.
// State is one of preparing, running, waiting, exited, cleaned.
type Report struct {
	State     string `json:"state"`
	SessionID string `json:"sessionID,omitempty"`
	Folder    string `json:"folder,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	// Error says why the runner could not do the run (e.g. a repo is not
	// bound on this machine); it becomes the run's reason.
	Error string `json:"error,omitempty"`
	// Step is where an auto run is (HERO-285), shown on the run line.
	Step string `json:"step,omitempty"`
	// Steps are the auto run's node passes so far (newest last); older
	// runners leave it out and the hub keeps showing Step.
	Steps []model.RunStep `json:"steps,omitempty"`
}

// ReportReply tells the runner whether the owner asked it to stop.
type ReportReply struct {
	Cancel bool   `json:"cancel"`
	State  string `json:"state"`
}
