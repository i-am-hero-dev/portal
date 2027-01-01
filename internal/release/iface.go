package release

import (
	"context"
	"io"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Errors of the package.
var (
	ErrNotFound = errx.NotFound("nothing is known about the releases of this project")
	ErrNoMark   = errx.NotFound("this hold or approval is not in force any more")
	// ErrOtherScope: the owner confirmed something else than what would be stored.
	ErrOtherScope = errx.Conflict("nothing was approved: what this Approve covers has changed since the page was loaded. Reload the page, press the button again and read what it asks")
	// ErrPersonsMark: an orchestrator run may end only what an agent set.
	ErrPersonsMark = errx.Forbidden("a person or iamhero itself (a rollback of production, a check) set this mark, so an orchestrator run cannot end it. Ask the owner to clear it on the Release card (card_url of release_candidate) or on the task page: an answer to ask_owner alone does not clear it")
	// ErrPersonSaidNo: an orchestrator run may not undo a withdrawal.
	ErrPersonSaidNo = errx.Forbidden("a person withdrew an approval of this commit, so an orchestrator run cannot approve it again. An ok review of the commit lets it ship (guide topic release); the owner can also approve it on the Release card (card_url of release_candidate)")
	// ErrGateTaken: another mark of the commit has the RunGate.
	ErrGateTaken = errx.Conflict("the approvals of this commit changed at the same moment: try again")
	// ErrRollbackKnown: this rollback has set its hold before.
	ErrRollbackKnown = errx.Conflict("this rollback has set its hold already")
	// ErrNotRunning: the hub itself is built from this repo and runs another commit.
	ErrNotRunning = errx.Conflict("this server does not run that commit: what is known to be on production did not change")
	// ErrOldTagGone: the old tag of a release was removed, but GitHub did not say
	// that it took the new one. It may be there.
	ErrOldTagGone = errx.Conflict("the old release tag is removed, the new one is not confirmed")
	// ErrNoAccess: the GitHub App may not read the repo for this tenant.
	ErrNoAccess = errx.Forbidden("the iamhero GitHub App cannot read this repo")
	// ErrNoLog: GitHub has no log of this job for the GitHub App.
	ErrNoLog = errx.NotFound("GitHub does not give the log of this job")
)

// Lines keeps one Line per project.
type Lines interface {
	// Get returns the project's line in the tenant of ctx, or ErrNotFound.
	Get(ctx context.Context, projectID bson.ObjectID) (*model.Line, error)
	// SetProduction records what is on production, creating the line. It does
	// not touch the commits: they are read again in the background.
	SetProduction(ctx context.Context, projectID bson.ObjectID, repo, sha string, at time.Time) error
	// SaveRead stores what was read of the branch: Base, Branch, Head,
	// OffBranch, Total, Commits, Shipped, ShippedIn, ReadAt. A line that has another repo by now
	// is left alone.
	SaveRead(ctx context.Context, l *model.Line) error
	// SetChecks replaces the names of the checks main must pass, creating the
	// line. It notes the time when one is new: what was read before does not count.
	// from is one of model.ChecksFrom*, "" keeps what is set.
	SetChecks(ctx context.Context, projectID bson.ObjectID, names []string, from string) error
	// SaveProblem records why the last read failed.
	SaveProblem(ctx context.Context, projectID bson.ObjectID, problem string) error
}

// Rollback says that production of a repo went back to an older commit.
type Rollback struct {
	Repo string
	SHA  string   // what runs now
	Off  []string // the commits that are not live any more, the first one after SHA last
	// ID is this one rollback, the same when its marker is sent again; "" = not
	// known, then it counts as a new one.
	ID string
}

// SystemHold is a hold that a check of iamhero sets, once per Key.
type SystemHold struct {
	SHA    string // full
	Key    string // what it is for, such as the id of a finding
	By     string // the name of the check, as people read it
	Reason string
}

// Marks keeps the holds and approvals.
type Marks interface {
	// Add stores a mark. One rollback holds a commit once: a second mark with the
	// same RollbackID is ErrRollbackKnown, also when the first was cleared since.
	// A mark with RunGate is ErrGateTaken when the commit has one.
	Add(ctx context.Context, m *model.Mark) error
	// AddOnce is Add for a mark with a Key. When the project has a mark with that key,
	// in force or cleared, it changes nothing and returns that one, and added is false.
	AddOnce(ctx context.Context, m *model.Mark) (stored *model.Mark, added bool, err error)
	// Open returns the marks in force on these commits of the project.
	Open(ctx context.Context, projectID bson.ObjectID, shas []string) ([]model.Mark, error)
	// Get returns a mark that is in force, or ErrNoMark.
	Get(ctx context.Context, projectID, id bson.ObjectID) (*model.Mark, error)
	// Clear ends a hold or an approval that is in force and returns it, or
	// ErrNoMark. In the same write it takes the RunGate of the commit (gate), or
	// ErrGateTaken and nothing changed, or gives back the one it had.
	Clear(ctx context.Context, projectID, id bson.ObjectID, by *actor.Actor, at time.Time, gate bool) (*model.Mark, error)
	// Gate returns the mark that has the RunGate of the commit, in force or not,
	// or ErrNoMark.
	Gate(ctx context.Context, projectID bson.ObjectID, sha string) (*model.Mark, error)
	// Withdrawn reports whether anyone but an agent ended an approval of the
	// commit. One that does not say who counts as a person's.
	Withdrawn(ctx context.Context, projectID bson.ObjectID, sha string) (bool, error)
}

// Steps keeps how checks, builds and deploys of commits ended.
type Steps interface {
	// Save stores a step in place of an older run of the same name at the commit.
	Save(ctx context.Context, st *model.Step) error
	// LogRead stores Log, Failures and More of st, and has the orchestrator told now
	// unless it was. Nothing changes when a newer run of the step is stored (another
	// At) or its log was read already.
	LogRead(ctx context.Context, st *model.Step, now time.Time) error
	// Of returns the steps of a commit, the oldest first.
	Of(ctx context.Context, projectID bson.ObjectID, sha string) ([]model.Step, error)
	// Last returns the newest step of a name, nil when there is none.
	Last(ctx context.Context, projectID bson.ObjectID, name string) (*model.Step, error)
	// Since returns the steps of a name, of any commit, that ended after at.
	Since(ctx context.Context, projectID bson.ObjectID, name string, at time.Time) ([]model.Step, error)
}

// JobLog names a failed job of a repo whose log is to be read, and its step.
type JobLog struct {
	TenantID  string        `json:"tenantID"`
	ProjectID bson.ObjectID `json:"projectID"`
	Repo      string        `json:"repo"`
	Job       int64         `json:"job"`
	SHA       string        `json:"sha"`
	Name      string        `json:"name"`
	At        time.Time     `json:"at"`
}

// JobLogs opens the logs of jobs at GitHub.
type JobLogs interface {
	// JobLog returns the log; the caller closes it. ErrNoLog: it is gone, or the App
	// may not read it, so another try is of no use.
	JobLog(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string, job int64) (io.ReadCloser, error)
}

// Tagger puts the tag of a release on a commit at GitHub.
type Tagger interface {
	// TagRelease creates the tag TagName(sha). again removes the one that is there
	// first: only a new tag starts the workflow. An error after it is gone is
	// ErrOldTagGone, and the next try is one without again: a tag that is there
	// then is the new one.
	TagRelease(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, sha string, again bool) error
}

// CommitStatus is where one commit is on its way to users.
type CommitStatus struct {
	SHA, Production string
	Where           string // one of model.Where*
	Steps           []model.Step
	Tasks           []string // that have the commit
	Released        []string // that went live with it, also with earlier commits
}

// AllLines reads across tenants, for the webhook and background jobs only.
type AllLines interface {
	// OfRepo returns the lines of a repo, without their commits.
	OfRepo(ctx context.Context, repo string) ([]model.Line, error)
	// Repos are the repos that have a line.
	Repos(ctx context.Context) ([]string, error)
	// CheckFinished notes that the check finished at sha, on the lines of repo that
	// require it and hold the commit, or take the checks from pull requests, for its commit may be merged at this moment, or know it as a head whose read is still to
	// come. It reports whether there is one.
	CheckFinished(ctx context.Context, repo, sha, check string) (bool, error)
	// AddHead remembers that the branch of repo pointed at sha, and reports
	// whether a project releases the repo.
	AddHead(ctx context.Context, repo, sha string) (bool, error)
}

// Branch is what GitHub says about a repo's default branch.
type Branch struct {
	Name, Head string
	// Known is false when the repo has no such base commit.
	Known   bool
	Total   int
	Commits []BranchCommit
}

// BranchCommit is a commit as GitHub returns it.
type BranchCommit struct {
	SHA, Message, URL string
	At                time.Time
	Parents           []string
}

// GitHub reads a repo for a project.
type GitHub interface {
	Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (Repo, error)
}

// Repo is one repo seen through a short-lived read-only token.
type Repo interface {
	// Since returns the default branch and its commits after base, none when
	// there are more than limit.
	Since(ctx context.Context, base string, limit int) (*Branch, error)
	// History lists sha and the newest commits it is built on, up to limit.
	History(ctx context.Context, sha string, limit int) ([]string, error)
	// CleanMerge reports whether a merge commit only brings its parents together:
	// no conflict was resolved in it, nothing was added or left out. ancestor is
	// the only newest commit both parents are built on.
	CleanMerge(ctx context.Context, sha string, parents []string, ancestor string) (bool, error)
	// Files lists the files a commit changed, both names of a rename, and whether
	// that is all of them.
	Files(ctx context.Context, sha string) (files []string, all bool, err error)
	// ReadFile reads one file at a commit; found is false when it has none there.
	ReadFile(ctx context.Context, sha, path string) (body []byte, found bool, err error)
	// Checks returns the check runs of a commit made by apps that count.
	Checks(ctx context.Context, sha string) ([]model.Check, error)
}
