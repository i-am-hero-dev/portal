// Package delivery tracks where a task's work is on its way to users
// (HERO-95/99): branch, pull request, merged, deployed.
package delivery

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
)

// ErrNotFound: the task has no delivery record yet (nothing seen on GitHub).
var ErrNotFound = errx.NotFound("no delivery record")

// Storage keeps one delivery record per task.
type Storage interface {
	// Find returns the task's record, or ErrNotFound.
	Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	// Save writes the whole record (insert or replace) for its task.
	Save(ctx context.Context, d *model.Delivery) error
	// ByTasks returns the records of the given tasks in ONE query; tasks
	// without a record are simply absent. For list pages (HERO-101).
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
	// WithCommits returns the tenant's records that hold any of the full
	// commit shas (at most MaxDeployCommits are asked at once).
	WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error)
	// Undeployed returns the project's merged records with no deploy to env.
	Undeployed(ctx context.Context, projectID bson.ObjectID, env string) ([]model.Delivery, error)
}

// MaxDeployCommits bounds one deploy marker: a release older than that many
// commits is marked by its newest ones only.
const MaxDeployCommits = 500

// Deploy is a deploy marker: the commits that went live in env.
type Deploy struct {
	Env     string
	SHA     string   // the released head
	Commits []string // full shas released since the previous deploy
}

// DeployResult says which tasks the release marked.
type DeployResult struct {
	Tasks []string `json:"tasks"`
}

// CIRecorder is the task side of check runs: it keeps the run as the result
// of the task's matching @ci scenarios (HERO-144). ctx carries the tenant.
// It is optional: a deployment without it ignores check runs.
type CIRecorder interface {
	RecordCheckRun(ctx context.Context, taskID bson.ObjectID, run CheckRun) error
}

// AutoMergeTrigger starts the auto-merge flow of one PR (HERO-171). It is
// optional: a hub without Temporal or without the setting ignores check runs
// for this purpose. An error is logged by the caller and never fails the
// webhook: the next completed check run of the commit tries again.
type AutoMergeTrigger interface {
	Trigger(ctx context.Context, req AutoMergeRequest) error
}
