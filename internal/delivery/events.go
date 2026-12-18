package delivery

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Push is a GitHub push, reduced to what delivery needs. Repo is
// "owner/name"; Ref the pushed ref ("refs/heads/main").
type Push struct {
	// Installation is the GitHub App installation that sent the event; only
	// tenants bound to it receive the event (HERO-116).
	Installation  int64
	Repo          string
	Ref           string
	DefaultBranch string
	After         string // new head sha
	Deleted       bool   // the branch was deleted
	Commits       []PushCommit
}

// PushCommit is one commit of a push.
type PushCommit struct {
	SHA     string
	Message string
	URL     string
	At      time.Time
}

// PullRequest is a GitHub pull_request event, reduced. Every action updates
// the delivery record of the task it names; "opened" also becomes an inbox
// item, so a PR from someone else is not missed.
type PullRequest struct {
	Installation int64 // see Push.Installation
	Action       string
	Author       string // GitHub login of who opened the PR
	Body         string
	Repo         string
	Number       int
	Title        string
	URL          string
	State        string // open or closed
	Merged       bool
	MergeSHA     string
	HeadBranch   string
}

// Issue is a GitHub issues event, reduced. Only "opened" is used: a new
// issue becomes an inbox item of each tenant the App installation is bound
// to, whether or not a project lists the repo.
type Issue struct {
	Installation int64 // see Push.Installation
	Action       string
	Repo         string
	Number       int
	Title        string
	Body         string
	URL          string
	Author       string
}

// CheckRun is a completed GitHub check run, reduced. A task whose @ci
// scenario names the check (`check: <name>`) gets its result as evidence
// (HERO-144).
type CheckRun struct {
	Installation int64 // see Push.Installation
	Repo         string
	Name         string // the check run name, at most 100 characters
	SHA          string // head_sha: the full 40-character commit sha
	// AppID is check_run.app.id: the GitHub App that created the run (0 when
	// GitHub sent none). Only runs of an allowed app count as evidence.
	AppID      int64
	Conclusion string    // success, failure, neutral, cancelled, skipped, timed_out, ...
	URL        string    // html_url of the run
	At         time.Time // completed_at; now when GitHub sent none
	// CommitUnix is the head commit's timestamp in unix seconds (0 when
	// absent; an int, not a time.Time, keeps this struct small enough to pass
	// by value): it orders runs of different commits, which At cannot (a slow
	// old run finishes late).
	CommitUnix int64
}

// AutoMergeRequest asks the auto-merge flow (HERO-171) to look at one PR
// after a check run completed on its head. It is only a hint: the flow
// re-reads every fact from GitHub and the hub's own records before it acts.
type AutoMergeRequest struct {
	TenantID  string
	ProjectID bson.ObjectID
	TaskID    bson.ObjectID
	TaskKey   string
	Repo      string // owner/name
	PR        int
	SHA       string // the head sha the check run belongs to
}
