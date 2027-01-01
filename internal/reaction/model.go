// Package reaction starts and follows the reviews a hand-over asks for by
// itself: the ones a tier lists as reactions, and the review of every hand-over
// a project can turn on. One record per task, commit and kind of review says
// where that review is, and the merge and the close wait for the records that
// hold them.
//
// The waiter does the work (plan.go, attempt.go, effects.go, workflow.go): it
// calls GitHub and starts runs, which no request may wait for. The hub only
// starts it, stores the verdict a runner posts, and reads the records.
package reaction

import (
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// States of a review.
const (
	StateRequested = "requested" // asked for; an attempt runs, or is about to
	StateOK        = "ok"
	StateBack      = "back"
	StateFailed    = "failed"  // no reviewer could do it; Reason says why
	StateExpired   = "expired" // the last reviewer ran out of time
)

// Who asked for a review.
const (
	SourceProject = "project" // the project reviews every hand-over
	SourceTier    = "tier"    // the task's tier lists it
)

// Errors of the domain.
var (
	ErrNotFound = errx.NotFound("review not found")
	// ErrNotWaiting: the record does not wait for this run's verdict (any more).
	ErrNotWaiting = errx.Conflict("this review is over: another reviewer has it, a newer commit replaced it, or it ran out of time")
	// ErrReplaced is ErrNotWaiting because a newer commit came while the verdict was stored.
	ErrReplaced = fmt.Errorf("a newer commit came just now: %w", ErrNotWaiting)
	// ErrUnread is ErrNotWaiting when the record could not be read again to say why.
	ErrUnread = fmt.Errorf("what became of the review could not be read: %w", ErrNotWaiting)
)

// Record is one review of one commit of a task.
type Record struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	OwnerID   string        `bson:"ownerID,omitempty"` // whose machines may do it
	TaskID    bson.ObjectID `bson:"taskID"`
	TaskKey   string        `bson:"taskKey"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Repo      string        `bson:"repo"` // owner/name, lower case
	SHA       string        `bson:"sha"`  // the last commit of the hand-over
	// Commits are all commits the hand-over named in Repo, SHA among them.
	Commits []string `bson:"commits,omitempty"`
	// Left are commits that a hand-over named in Repo although a forced push had taken
	// them out of the work: no review reads them, and none is waited for.
	Left []string `bson:"left,omitempty"`
	// Skipped are commits that a plan left out as closed-only, of any repo, see skipped.
	Skipped []Skip `bson:"skipped,omitempty"`
	// Pushed: SHA was pushed after a back and nobody handed it over, so no report
	// names it. A later plan takes it from here.
	Pushed bool `bson:"pushed,omitempty"`
	// ForRelease: SHA was on main and no report named it when the review was asked for. Its
	// verdict is about that commit for the release and never about the task, also when the
	// commit is reported later: that asks for another record.
	ForRelease bool `bson:"forRelease,omitempty"`
	// PR is the pull request whose last commit SHA was when it was pushed after a back
	// and nobody handed it over; 0 = none. See Target.
	PR int `bson:"pr,omitempty"`
	// Quiet: SHA was the last commit of a pull request and pushed after the last hand-over,
	// so nobody had handed it over. Set when the record is made, never later.
	Quiet  bool   `bson:"quiet,omitempty"`
	Review string `bson:"review"` // a tasktier.Review constant
	// AnyModel: a codex review that stands for a check, so the ok of any other model
	// answers it too.
	AnyModel bool   `bson:"anyModel,omitempty"`
	Holds    string `bson:"holds"` // what waits for an ok, a tasktier.Holds constant
	Source   string `bson:"source"`
	State    string `bson:"state"`
	Reason   string `bson:"reason,omitempty"` // why it failed or expired
	// Stale: a newer commit of the repo was handed over. It holds nothing.
	Stale    bool      `bson:"stale,omitempty"`
	Renewals int       `bson:"renewals,omitempty"` // asked anew so often, see renewed.go
	Attempts []Attempt `bson:"attempts,omitempty"`
	// Earlier are the attempts from before the record was replaced and came back. They count
	// for nothing, and are only here to know a late verdict of one.
	Earlier []Attempt         `bson:"earlier,omitempty"`
	Verdict *taskmodel.Review `bson:"verdict,omitempty"`
	// Taken: the verdict is of a review that somebody else started on the commit. It
	// did what follows from it already.
	Taken bool `bson:"taken,omitempty"`
	// SaidRun is the run whose verdict got its comment: deleted, it is not counted again.
	SaidRun bson.ObjectID `bson:"saidRun,omitempty"`
	// FileFollowUps: the verdict was set aside (a release review, a commit of main) and its
	// follow-ups go to the follow-up task, which the workflow does when it posts it.
	FileFollowUps bool `bson:"fileFollowUps,omitempty"`

	// Finished: all that follows from a verdict that was set aside is done, so the record
	// can give way to a new review of the commit.
	Finished bool `bson:"finished,omitempty"`

	// CommittedAt is the committer's time of SHA, or of the work below it when SHA
	// is a merge or was made by GitHub (Commit.WorkAt). Zero: nobody can be named
	// as the author.
	CommittedAt time.Time `bson:"committedAt"`
	// OfReport: asked for a review of a hand-over without a commit, never stored.
	OfReport bool `bson:"-"`

	CreatedAt time.Time  `bson:"createdAt"`
	UpdatedAt time.Time  `bson:"updatedAt"`
	EndedAt   *time.Time `bson:"endedAt,omitempty"`
	// Round is Task.Round, read before anybody could read the verdict: the verdict
	// moves only a task that is still there. nil: not known, it moves nothing.
	Round *int `bson:"round,omitempty"`
}

// Attempt is one reviewer asked. RunID is chosen before the run is stored, so
// a repeated start finds its own run.
type Attempt struct {
	RunID bson.ObjectID `bson:"runID"`
	Model string        `bson:"model"`
	// Session is the session asked, which posts its verdict itself; RunID is then the
	// review_id it answers with. For an open Codex session that is the id of the message
	// to it, and no run has it. "" = a run whose verdict the runner posts.
	Session   string    `bson:"session,omitempty"`
	StartedAt time.Time `bson:"startedAt"`
	// KeepsRequest: the message to an open session is stored in Request before it is sent.
	// An attempt without it was asked with the plain text.
	KeepsRequest bool   `bson:"keepsRequest,omitempty"`
	Request      string `bson:"request,omitempty"`
	Problem      string `bson:"problem,omitempty"` // why it gave no verdict
	// Cancelled: somebody ended its review with end_review. A verdict that still comes is a
	// record alone; one of an attempt that ran out of time can take an earlier ok back.
	Cancelled bool `bson:"cancelled,omitempty"`
	// AcceptedAt is when the hub began to store a verdict of it.
	AcceptedAt *time.Time `bson:"acceptedAt,omitempty"`
	// AnsweredLate are the comments of the answers that did not settle the record and were taken
	// while nothing had replaced it. Their follow-ups are filed whatever comes after.
	AnsweredLate []bson.ObjectID `bson:"answeredLate,omitempty"`
}

// Last is the newest attempt, nil before the first.
func (r *Record) Last() *Attempt {
	if len(r.Attempts) == 0 {
		return nil
	}
	return &r.Attempts[len(r.Attempts)-1]
}

// VerdictID names the verdict of the record: the run that gave it. The record keeps it while
// what follows from the verdict is done, so each try has the same one. A review that takes
// the place of this one has another run. "" before the first attempt.
func (r *Record) VerdictID() string {
	if a := r.Last(); a != nil {
		return a.RunID.Hex()
	}
	return ""
}

// ShortSHA is the first 8 digits of the commit.
func (r *Record) ShortSHA() string { return r.SHA[:min(8, len(r.SHA))] }

// isOfRound: nobody moved the task since the verdict was given.
func (r *Record) isOfRound(t *taskmodel.Task) bool { return r.Round != nil && *r.Round == t.Round() }

// person is whose review it is; a record without one is the tenant's own.
func (r *Record) person() string {
	if r.OwnerID != "" {
		return r.OwnerID
	}
	return r.TenantID
}

// foreign: its verdict was given at a commit that is not the work of the task.
func (r *Record) foreign() bool { return r.Verdict != nil && r.Verdict.Foreign }

// setAside: it says nothing of the task, ok or back.
func (r *Record) setAside() bool { return r.ForRelease || r.foreign() }

// known leaves out the reviews of commits that are not known to be on main. Those of a
// commit of main that no report names stay: the commit has its verdict for the release.
func known(all []Record) []Record {
	return slices.DeleteFunc(slices.Clone(all), func(r Record) bool { return !r.ForRelease && r.foreign() && r.Verdict.About == "" }) //nolint:gocritic // a few
}

// counted leaves out the records that say nothing of the task: the commit has no review
// then, and gets one when it becomes work of the task.
func counted(all []Record) []Record {
	return slices.DeleteFunc(slices.Clone(all), func(r Record) bool { return r.setAside() }) //nolint:gocritic // a few
}

// HoldsMerge and HoldsClose: what waits for this record's ok.
func (r *Record) HoldsMerge() bool {
	return !r.Stale && !r.setAside() && r.State != StateOK && (r.Holds == tasktier.HoldsMerge || r.Holds == tasktier.HoldsBoth)
}

// HoldsClose is HoldsMerge for closing the task.
func (r *Record) HoldsClose() bool {
	return !r.Stale && !r.setAside() && r.State != StateOK && (r.Holds == tasktier.HoldsClose || r.Holds == tasktier.HoldsBoth)
}

// Says is the state in words, as the end of "the check review of 1a2b3c4d …".
func (r *Record) Says() string {
	if r.foreign() {
		return "read a commit that is not known as work of the task"
	}
	switch r.State {
	case StateOK:
		return "said ok"
	case StateBack:
		return "said back"
	case StateFailed, StateExpired:
		return "got no reviewer: " + r.Reason
	}
	return "is not done yet"
}

// Strictest combines two holds: what either of them holds is held.
func Strictest(a, b string) string {
	merge := a == tasktier.HoldsMerge || b == tasktier.HoldsMerge || a == tasktier.HoldsBoth || b == tasktier.HoldsBoth
	shut := a == tasktier.HoldsClose || b == tasktier.HoldsClose || a == tasktier.HoldsBoth || b == tasktier.HoldsBoth
	switch {
	case merge && shut:
		return tasktier.HoldsBoth
	case merge:
		return tasktier.HoldsMerge
	case shut:
		return tasktier.HoldsClose
	}
	return tasktier.HoldsNone
}

// names reports whether the record is about the commit.
func (r *Record) names(sha string) bool {
	return SameCommit(r.SHA, sha) || slices.ContainsFunc(r.Commits, func(c string) bool { return SameCommit(c, sha) })
}
