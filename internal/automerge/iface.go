package automerge

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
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
