package proto

import (
	"context"
	"time"

	"iamhero.dev/internal/runner/model"
)

// LeaseHeader carries the hub lease epoch. Zero on a lease request advertises support.
const LeaseHeader = "X-Run-Lease-Epoch"

type epochKey struct{}

// WithLeaseEpoch binds all requests for one run to its original grant, even
// when another goroutine acquires a new grant for the same run.
func WithLeaseEpoch(ctx context.Context, epoch int64) context.Context {
	return context.WithValue(ctx, epochKey{}, epoch)
}

// LeaseEpoch returns false for clients predating fenced leases.
func LeaseEpoch(ctx context.Context) (int64, bool) {
	e, ok := ctx.Value(epochKey{}).(int64)
	return e, ok
}

// Report is the body of a report: the run's state as the runner sees it.
// State is one of preparing, running, waiting, exited, cleaned.
type Report struct {
	// Number orders the reports of a run: a new one has a higher number, a copy
	// that is sent again has the same. The hub applies only a number above the
	// newest it applied. 0 is a runner that does not number them.
	Number        int64  `json:"number,omitempty"`
	KeeperIssue   string `json:"keeperIssue,omitempty"`
	KeeperSession bool   `json:"keeperSession,omitempty"`
	State         string `json:"state"`
	SessionID     string `json:"sessionID,omitempty"`
	// VerdictCode comes with the start of a session that reviews a commit: the hub
	// refuses a verdict without it.
	VerdictCode string `json:"verdictCode,omitempty"`
	// Folder is where the run works; in a hosted session's "cleaned", where it can be continued.
	Folder   string `json:"folder,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	// Error says why the runner could not do the run (e.g. a repo is not
	// bound on this machine); it becomes the run's reason.
	Error string `json:"error,omitempty"`
	// Step is where an auto run is, shown on the run line.
	Step string `json:"step,omitempty"`
	// Steps are the auto run's node passes so far (newest last); older
	// runners leave it out and the hub keeps showing Step.
	Steps []model.RunStep `json:"steps,omitempty"`
	// LimitUntil: the agent stopped at the usage limit of its login and goes on by
	// itself then. It counts in a "running" report only, and one without it says
	// that the agent works.
	LimitUntil *time.Time `json:"limitUntil,omitempty"`
	// Past comes with the "running" of each start of a hosted review of a commit: what its
	// prompt has of the findings of earlier reviews.
	Past *model.PastPoints `json:"past,omitempty"`
	// ReviewFiles are the files that the commit under review changes, in the one report
	// that follows its checkout: empty when they are not known, nil in any other report. The
	// hub refuses a back about other files alone.
	ReviewFiles []string `json:"reviewFiles,omitzero"`
}

// ReportReply tells the runner whether the owner asked it to stop.
type ReportReply struct {
	// CheckLiveGoal asks the host to report the capability before the first turn.
	CheckLiveGoal bool   `json:"checkLiveGoal,omitempty"`
	Cancel        bool   `json:"cancel"`
	State         string `json:"state"`
	// Last is the newest report number the hub applied to the run. Above the
	// number of this report: this one changed nothing. 0: the hub does not know
	// numbers, so nothing may be sent twice.
	Last int64 `json:"last,omitempty"`
}
