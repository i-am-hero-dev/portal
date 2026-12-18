// Package tierdiff records a task's actual tier when it is handed over for
// review: the same classifier auto-merge uses before a merge, run
// over the task's pull requests, or over its commits when it has none. It is a
// Temporal workflow because it calls GitHub and must not slow down the status
// change that starts it. For manual work this is the only moment the actual
// tier is computed.
package tierdiff

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// ErrNoAccess: the iamhero GitHub App cannot read the repo.
var ErrNoAccess = errors.New("the iamhero GitHub App cannot read this repo")

// Pull is a pull request as far as the classifier needs it.
type Pull struct {
	Open, Merged bool
	HeadSHA      string
	// Files are the changed paths, both names of a rename. Full is false when
	// GitHub has more files than were listed.
	Files []string
	Full  bool
}

// Commit is one commit's changed paths; Full is false when GitHub cut the list.
type Commit struct {
	Files []string
	Full  bool
}

// GitHub opens a repo as the App; the tenant is explicit (no session here).
type GitHub interface {
	Open(ctx context.Context, tenantID, repo string) (Repo, error)
}

// Repo reads diffs of one repo.
type Repo interface {
	Pull(ctx context.Context, number int) (Pull, error)
	Commit(ctx context.Context, sha string) (Commit, error)
}

// Tasks loads the task.
type Tasks interface {
	Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
}

// Runs lists the PRs that runs of a task recorded (repo, number).
type Runs interface {
	PRs(ctx context.Context, taskID bson.ObjectID) ([]RunPR, error)
}

// RunPR is a PR a run recorded.
type RunPR struct {
	Repo   string
	Number int
}

// Tiers is the tier service as this flow needs it. Applies is false for a
// project without a confirmed repo, whose tasks have no tier. StagePending
// prepares the hand-over's pending actual, which is stored with the move to
// review; RecordDiff completes that pending actual,
// once, and says whether it did (false: it was done already, or a newer
// hand-over replaced this one).
type Tiers interface {
	Applies(ctx context.Context, t *taskmodel.Task) (bool, error)
	StagePending(ctx context.Context, t *taskmodel.Task, gen string) error
	RecordDiff(ctx context.Context, t *taskmodel.Task, gen string, d tasktier.Diff, reason string) (bool, error)
}
