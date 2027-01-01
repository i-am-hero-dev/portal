// Package model holds the delivery record of a task: where the
// work of a task is on its way to users — a branch, a pull request, merged
// into the default branch, deployed to an environment. It sits next to the
// task status and does not change it: "done" says the owner accepted the
// work, the delivery says whether it is live.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Stages, from the least to the most advanced.
const (
	StageNone     = ""
	StageBranch   = "branch"
	StagePR       = "pr"
	StageMerged   = "merged"
	StageDeployed = "deployed"
)

// PR states as GitHub reports them; merged is a closed PR with a merge.
const (
	PROpen   = "open"
	PRClosed = "closed"
	PRMerged = "merged"
)

// MaxCommits bounds the commits kept per task (newest kept): a long task
// must not grow the document without end. Merges of its pull requests stay as well.
const MaxCommits = 50

// Delivery is one task's record; one document per (tenant, task).
type Delivery struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	TaskKey   string        `bson:"taskKey"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Branches  []Branch      `bson:"branches,omitempty"`
	Commits   []Commit      `bson:"commits,omitempty"`
	PRs       []PR          `bson:"prs,omitempty"`
	// Deploys is filled by the deploy marker.
	Deploys []Deploy `bson:"deploys,omitempty"`
	// States say what became of the commits, the oldest first. Apply keeps them.
	States []CommitState `bson:"states,omitempty"`
	// AutoMerges is what the auto-merge gate decided per PR head sha.
	AutoMerges []AutoMerge `bson:"autoMerges,omitempty"`
	// Finishes are the merges by auto-merge that the task was not told about yet.
	Finishes   []MergeFinish    `bson:"finishes,omitempty"`
	Unanswered []UnansweredHold `bson:"unansweredHolds,omitempty"`
	// Opened are the pull requests that iamhero opened for a session of the task.
	Opened []OpenedPR `bson:"opened,omitempty"`
	// CIAsks are the heads whose checks iamhero started by a label.
	CIAsks []CIAsk `bson:"ciAsks,omitempty"`
	// Reruns are the checks that were cut off and that iamhero had run once more.
	Reruns []Rerun `bson:"reruns,omitempty"`
	// Builds are the builds that the owner asked for.
	Builds    []HandBuild `bson:"builds,omitempty"`
	UpdatedAt time.Time   `bson:"updatedAt"`
	// Version grows by one with every save; a save over a newer one is refused. 0 = never counted.
	Version  int64    `bson:"version,omitempty"`
	Deployed []string `bson:"-" json:"-"` // set by SetDeployed; nil: not read
}

// Branch is a non-default branch whose name carries the task key.
type Branch struct {
	Repo    string    `bson:"repo"` // owner/name
	Name    string    `bson:"name"`
	LastSHA string    `bson:"lastSHA"`
	At      time.Time `bson:"at"`
	// Old are the last commits it had before, each once, at most maxOld: what a forced
	// push took away before there was a pull request (PR.OldHeads).
	Old []string `bson:"old,omitempty"`
}

// Commit is a commit that names the task (message or branch).
type Commit struct {
	Repo  string `bson:"repo"`
	SHA   string `bson:"sha"`
	Title string `bson:"title"`
	// Mention: the message only names the task, the commit is the work of others. It
	// needs no review for this task.
	Mention bool `bson:"mention,omitempty"`
	// OnDefault is true when the commit reached the default branch (a push
	// to main, or the merge of a PR): the work is merged.
	OnDefault bool `bson:"onDefault,omitempty"`
	// LandedAt is when a commit that was first on a branch reached the default
	// one: a deploy between the two did not bring it.
	LandedAt time.Time `bson:"landedAt,omitempty"`
	// ReleasedAt is when a release that has this very commit came to production. A
	// time alone does not tell: the release may be of another repo, or older.
	ReleasedAt time.Time `bson:"releasedAt,omitempty"`
	// MarkedAt is when the latest production marker had it, see DropDeploy.
	MarkedAt time.Time `bson:"markedAt,omitempty"`
	// Prev is a commit of the same branch that this one was made on top of: the
	// task's commit before it in the push, or the head the branch had before.
	// "" when no such commit is known, as after a forced push.
	Prev string `bson:"prev,omitempty"`
	// Start: a new branch began with this commit, so it has no earlier one that
	// the main branch does not have.
	Start bool `bson:"start,omitempty"`
	// ByMessage: only the message of a pushed commit tied it to the task, never the task's
	// branch or pull request. Only such a commit may be taken out again when it turns out
	// to be another pull request's merge. A record from before this field has it false,
	// so nothing it holds is ever taken out.
	ByMessage bool      `bson:"byMessage,omitempty"`
	URL       string    `bson:"url,omitempty"`
	At        time.Time `bson:"at"`
}

// PR is a pull request with work of the task: it comes from the branch of the task, or a
// commit in it does (Work). Older records can have one that only its title tied to the
// task, see StrayPR.
type PR struct {
	Repo   string `bson:"repo"`
	Number int    `bson:"number"`
	Title  string `bson:"title"`
	URL    string `bson:"url"`
	State  string `bson:"state"`
	Branch string `bson:"branch"`
	// Fork: Branch is of another repo, so its name says nothing.
	Fork bool `bson:"fork,omitempty"`
	// Work is the last commit of the task in a pull request of another branch, "" when
	// it is the branch of the task. A review of the task may be of it, not of the head.
	Work string `bson:"work,omitempty"`
	// Base is the branch it goes into, "" for the default one.
	Base string `bson:"base,omitempty"`
	// BaseSHA is the commit of Base that an event named; it is not stored.
	BaseSHA string `bson:"-"`
	// MergeSHA is the commit that the merge made; empty until it is merged.
	MergeSHA string `bson:"mergeSHA,omitempty"`
	// LandedSHA is the commit of the default branch that brought it, for one that went
	// into another branch whose own pull request was squashed: MergeSHA never gets there.
	LandedSHA string `bson:"landedSHA,omitempty"`
	// HeadSHA is the last commit of the PR's branch, as of its last event or read (see
	// Delivery.Confirm): for a merged PR, the commit that was merged.
	HeadSHA string `bson:"headSHA,omitempty"`
	// HeadChanges counts how often HeadSHA changed in this record, also back to an
	// earlier commit; HeadTold is the count that the reviews were last told of.
	HeadChanges int `bson:"headChanges,omitempty"`
	HeadTold    int `bson:"headTold,omitempty"`
	// HeadAt is when HeadChanges last grew; zero before the first change.
	HeadAt time.Time `bson:"headAt,omitempty"`
	// ClosedAt is when State last became PRClosed, zero when not known, see ClosedBefore.
	ClosedAt time.Time `bson:"closedAt,omitempty"`
	// LabelFor is the count of HeadChanges that the label of the checks was last taken
	// off for. It is its own, so a label that GitHub did not take off is tried again.
	LabelFor int `bson:"labelFor,omitempty"`
	// Looks counts when this record was, or may have been, wrong about what the merge
	// goes by: a read put it right, an earlier commit came again, the state or the base
	// changed. A verdict or a check that came meanwhile was judged by the wrong values,
	// so the auto-merge looks once more. Looked is the count that it last did for. A new
	// commit does not count: its checks have it judged, and at first it has none.
	Looks  int `bson:"looks,omitempty"`
	Looked int `bson:"looked,omitempty"`
	// OldHeads are the earlier heads, each once, by when it was first replaced: a review may name one, and
	// after a forced push nothing else says that it was of this pull request.
	OldHeads []string `bson:"oldHeads,omitempty"`
	// Commits are the full shas that GitHub lists for a merged PR; empty until they are read.
	Commits []string   `bson:"commits,omitempty"`
	Checks  []PRCheck  `bson:"checks,omitempty"` // the finished ones of the head, one per name
	CI      *CIResult  `bson:"ci,omitempty"`     // of the check at HeadSHA, kept after the merge
	CIDue   *CIDue     `bson:"ciDue,omitempty"`  // the result at HeadSHA is still to be read
	Gate    *MergeGate `bson:"gate,omitempty"`   // what the last look of the auto-merge found, see GateNow
	// Build is the check that a label starts, as the last look named it, on any head.
	Build string `bson:"build,omitempty"`
	// Holds keep iamhero from merging it. A cleared one stays with who cleared it.
	Holds []PRHold  `bson:"holds,omitempty"`
	At    time.Time `bson:"at"`
}

// Deploy is a release of the task's work to an environment.
type Deploy struct {
	Env string    `bson:"env"`
	SHA string    `bson:"sha"`
	At  time.Time `bson:"at"`
	// MarkedAt is when the latest marker of this release came, see DropDeploy.
	MarkedAt time.Time `bson:"markedAt,omitempty"`
}

// EnvProduction is the environment that counts as "live": a deploy to any
// other env (staging, preview) is shown but does not clear "not live".
const EnvProduction = "production"

// Live reports whether the work is deployed to production.
func (d *Delivery) Live() bool { return d.LiveIn(EnvProduction) }

// mergedAfter reports a commit on the default branch later than t. Commit
// times come from git (a push) or from the merge event (a PR's merge sha),
// and a commit keeps the time it was first seen.
func (d *Delivery) mergedAfter(t time.Time) bool {
	for i := range d.Commits {
		if d.Commits[i].OnDefault && d.Commits[i].reachedDefault().After(t) {
			return true
		}
	}
	return false
}

// reachedDefault is when a commit of the default branch got there.
func (c *Commit) reachedDefault() time.Time {
	if c.LandedAt.IsZero() {
		return c.At
	}
	return c.LandedAt
}

// deployedSomewhere: a deploy to any env that has the latest merged work.
func (d *Delivery) deployedSomewhere() bool {
	for i := range d.Deploys {
		if !d.mergedAfter(d.Deploys[i].At) {
			return true
		}
	}
	return false
}

// Stage is the furthest point the work reached; "deployed" means any
// environment has the latest merged work, see Live for production.
func (d *Delivery) Stage() string {
	switch {
	case d == nil:
		return StageNone
	case d.deployedSomewhere():
		return StageDeployed
	case d.merged():
		return StageMerged
	case d.OpenPR() != nil:
		return StagePR
	case len(d.Branches) > 0 || len(d.Commits) > 0:
		return StageBranch
	}
	return StageNone
}

func (d *Delivery) merged() bool {
	for i := range d.PRs {
		// Merged into another branch, it is not on the default one yet.
		if d.PRs[i].State == PRMerged && d.PRs[i].Base == "" {
			return true
		}
	}
	for i := range d.Commits {
		if d.Commits[i].OnDefault {
			return true
		}
	}
	return false
}
