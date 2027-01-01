// Package publish releases a version of a library after the owner's yes, with no
// command in a terminal. An agent asks with ask_owner and "publish"; when the owner
// accepts, a workflow in the waiter has the library checked for leaks by a workflow
// of a private repo, which holds the patterns, and then puts the version tag on the
// reviewed commit. The library's own workflow publishes what is tagged.
//
// The owner's stored answer is the permission. It is read again right before the
// tag, so neither a run of the check nor a message can stand for it.
package publish

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	taskmodel "iamhero.dev/internal/task/model"
)

// Library is a repo that may be published this way, and what checks it first.
type Library struct {
	Repo      string // owner/name, lower case
	CheckRepo string // the repo of the workflow that checks it
	Workflow  string // its file name
}

// Libraries are the configured ones.
func Libraries(list []config.Library) []Library {
	out := make([]Library, 0, len(list))
	for _, l := range list {
		out = append(out, Library(l))
	}
	return out
}

// Run is a run of the check.
type Run struct {
	Done, OK bool
	URL      string
}

// GitHub is what iamhero does with its GitHub App.
type GitHub interface {
	// StartCheck starts the check of a version, unless its run is there.
	StartCheck(ctx context.Context, use Where, lib Library, c *Check) error
	// CheckRun returns the run of that check; nil = none yet.
	CheckRun(ctx context.Context, use Where, lib Library, c *Check) (*Run, error)
	// TagVersion puts the tag on the commit. A tag that is there already is fine
	// when it is on this commit, and an error when it is not.
	TagVersion(ctx context.Context, use Where, p *taskmodel.Publish) error
	// Published reports whether the repo has a release of the version.
	Published(ctx context.Context, use Where, p *taskmodel.Publish) (bool, error)
}

// Where is on whose behalf the App acts.
type Where struct {
	TenantID  string
	ProjectID bson.ObjectID
}

// Check names one check: Ask is "DEMO-1 Q2", the question that allowed it.
type Check struct {
	Ask, Version, SHA string
	// ID is made anew for each yes of the owner and stays the same when a step is
	// tried again. A run without it does not count, however new it is: it was not
	// started for this yes.
	ID string
}

// Title is the name of the check's run. The workflow builds it from its inputs, so
// a run of this name has checked this commit for this yes.
func (c *Check) Title() string { return c.Ask + " " + c.Version + " " + c.SHA + " " + c.ID }

// Verdicts reads the reviews of tasks.
type Verdicts interface {
	Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
}

// Tasks is what the workflow reads and writes on the task.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	// Comment stores a comment under the id, and answers task.ErrCommentExists when it is there.
	Comment(ctx context.Context, id bson.ObjectID, taskID, body, kind string) error
}

// Activity holds what the steps need.
type Activity struct {
	Libraries []Library
	GitHub    GitHub
	Tasks     Tasks
	Verdicts  Verdicts
	Log       *zap.Logger
}
