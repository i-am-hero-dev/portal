package automerge

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Errors the GitHub side maps its failures to.
var (
	// ErrMergeRefused: GitHub would not merge now (not mergeable, or the
	// head moved since the gate looked). Not retried: the gate looks again
	// on the next completed check.
	ErrMergeRefused = errors.New("github refused the merge")
	// ErrNoAccess: the iamhero GitHub App cannot act in the repo (not
	// installed, not bound to the tenant, or it lacks permissions).
	ErrNoAccess = errors.New("the iamhero GitHub App cannot merge in this repo")
)

// GitHub opens a repo as the iamhero GitHub App. The tenant is explicit: the
// installation must be bound to it, and an activity has no session.
type GitHub interface {
	Open(ctx context.Context, tenantID, repo string) (Repo, error)
}

// Repo is one repo seen through a short-lived installation token.
type Repo interface {
	PullRequest(ctx context.Context, number int) (PRState, error)
	// CheckRuns returns the latest check runs of the commit and how many
	// GitHub has in all.
	CheckRuns(ctx context.Context, sha string) (checks []Check, total int, err error)
	// Merge squash-merges the PR; sha is the head the gate judged.
	Merge(ctx context.Context, number int, sha, title string) error
}

// Tasks is the task side: read, comment, move. Comments and moves are made
// by the system actor, so the task timeline says "auto-merge" did them.
type Tasks interface {
	Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	Comment(ctx context.Context, id bson.ObjectID, body string) error
	MoveStatus(ctx context.Context, id bson.ObjectID, status string) error
}

// Said is the lock that keeps a comment to once per key across concurrent
// runs: Reserve is atomic (false = somebody holds the key), Release gives
// back only what this run reserved, after its comment failed.
type Said interface {
	Reserve(ctx context.Context, taskID bson.ObjectID, key string) (bool, error)
	Release(ctx context.Context, taskID bson.ObjectID, key string) error
}

// Settings is the project side.
type Settings interface {
	// Enabled is the project's "auto-merge agent PRs" setting.
	Enabled(ctx context.Context, projectID bson.ObjectID) (bool, error)
	// Repos are the project's repos, lowercase owner/name.
	Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// RequiredChecks are the check names the project requires on a PR head
	// (HERO-263); empty = none beyond "every check that ran passed".
	RequiredChecks(ctx context.Context, projectID bson.ObjectID) ([]string, error)
}

// Runs lists the PRs that runs of a task recorded.
type Runs interface {
	PRs(ctx context.Context, taskID bson.ObjectID) ([]RunPR, error)
}

// Tiers is the tier gate (HERO-511). It is optional: with none wired, or with
// the project's "tier gates" switch off, auto-merge is judged exactly as before.
type Tiers interface {
	// GatesOn: the project's switch is on and the task has a tier (a repo).
	GatesOn(ctx context.Context, t *taskmodel.Task) (bool, error)
	// JudgeMerge records the actual tier of the diff read for this head and
	// says whether the tier holds the merge.
	JudgeMerge(ctx context.Context, t *taskmodel.Task, d tasktier.Diff) (tasktier.Verdict, error)
}
