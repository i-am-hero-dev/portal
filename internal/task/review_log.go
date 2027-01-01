package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Limits of the review log.
const (
	DefaultVerdicts = 50
	MaxVerdicts     = 200
	// MaxHistory bounds the verdicts and reports of one task.
	MaxHistory = 200
)

// VerdictQuery asks for the review verdicts of one project.
type VerdictQuery struct {
	ProjectID bson.ObjectID
	Since     time.Time // from this time on
	// Before and BeforeID are the last verdict of the page before this one: only
	// older ones are read, by time and then by id. Zero = up to now.
	Before   time.Time
	BeforeID bson.ObjectID
	Limit    int // 0 = DefaultVerdicts
}

// ProjectVerdict is a verdict with the task it is about.
type ProjectVerdict struct {
	model.Comment `bson:",inline"`
	Task          VerdictTask `bson:"-"`
}

// VerdictTask is what a verdict shows of its task, as it is now.
type VerdictTask struct {
	Key    string `bson:"key"`
	Title  string `bson:"title"`
	Status string `bson:"status"`
}

// ReviewLog reads verdicts and reports without the comment bodies. It is apart
// from CommentService so that its many stubs need no new method.
type ReviewLog interface {
	// ProjectVerdicts are the newest verdicts first; more says that older ones
	// were left out by the limit. The caller must be allowed to see the project.
	// Verdicts that a merge brought from another task are left out.
	ProjectVerdicts(ctx context.Context, q VerdictQuery) (rows []*ProjectVerdict, more bool, err error)
	// TaskHistory are the structured verdicts and reports of a task the caller
	// may see, the newest first, at most MaxHistory; more says that older ones
	// were left out.
	TaskHistory(ctx context.Context, taskID bson.ObjectID) (rows []*model.Comment, more bool, err error)
}
