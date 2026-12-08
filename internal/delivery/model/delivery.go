// Package model holds the delivery record of a task (HERO-99): where the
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
// must not grow the document without end.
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
	// Deploys is filled by the deploy marker (HERO-100).
	Deploys []Deploy `bson:"deploys,omitempty"`
	// AutoMerges is what the auto-merge gate decided per PR head sha (HERO-171).
	AutoMerges []AutoMerge `bson:"autoMerges,omitempty"`
	UpdatedAt  time.Time   `bson:"updatedAt"`
}

// Branch is a non-default branch whose name carries the task key.
type Branch struct {
	Repo    string    `bson:"repo"` // owner/name
	Name    string    `bson:"name"`
	LastSHA string    `bson:"lastSHA"`
	At      time.Time `bson:"at"`
}

// Commit is a commit that names the task (message or branch).
type Commit struct {
	Repo  string `bson:"repo"`
	SHA   string `bson:"sha"`
	Title string `bson:"title"`
	// OnDefault is true when the commit reached the default branch (a push
	// to main, or the merge of a PR): the work is merged.
	OnDefault bool      `bson:"onDefault,omitempty"`
	URL       string    `bson:"url,omitempty"`
	At        time.Time `bson:"at"`
}

// PR is a pull request that names the task (title or head branch).
type PR struct {
	Repo     string    `bson:"repo"`
	Number   int       `bson:"number"`
	Title    string    `bson:"title"`
	URL      string    `bson:"url"`
	State    string    `bson:"state"`
	Branch   string    `bson:"branch"`
	MergeSHA string    `bson:"mergeSHA,omitempty"`
	At       time.Time `bson:"at"`
}

// Deploy is a release of the task's work to an environment.
type Deploy struct {
	Env string    `bson:"env"`
	SHA string    `bson:"sha"`
	At  time.Time `bson:"at"`
}

// EnvProduction is the environment that counts as "live": a deploy to any
// other env (staging, preview) is shown but does not clear "not live".
const EnvProduction = "production"

// Live reports whether the work is deployed to production.
func (d *Delivery) Live() bool { return d.LiveIn(EnvProduction) }

// LiveIn reports whether env has the task's latest merged work: a deploy to
// env, and no commit reached the default branch after it. A task merged
// again after its last deploy is not live until the next deploy (HERO-293:
// an older deploy kept a newer, undeployed merge looking live).
func (d *Delivery) LiveIn(env string) bool {
	if d == nil {
		return false
	}
	for i := range d.Deploys {
		if d.Deploys[i].Env == env && !d.mergedAfter(d.Deploys[i].At) {
			return true
		}
	}
	return false
}

// mergedAfter reports a commit on the default branch later than t. Commit
// times come from git (a push) or from the merge event (a PR's merge sha),
// and a commit keeps the time it was first seen.
func (d *Delivery) mergedAfter(t time.Time) bool {
	for i := range d.Commits {
		if d.Commits[i].OnDefault && d.Commits[i].At.After(t) {
			return true
		}
	}
	return false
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
	case d.openPR():
		return StagePR
	case len(d.Branches) > 0 || len(d.Commits) > 0:
		return StageBranch
	}
	return StageNone
}

func (d *Delivery) merged() bool {
	for i := range d.PRs {
		if d.PRs[i].State == PRMerged {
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

func (d *Delivery) openPR() bool {
	for i := range d.PRs {
		if d.PRs[i].State == PROpen {
			return true
		}
	}
	return false
}
