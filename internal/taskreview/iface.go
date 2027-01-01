package taskreview

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// Tasks is the task service as the review needs it.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	Update(ctx context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error)
}

// Comments adds the system comment that explains a verdict.
type Comments interface {
	CreateTyped(ctx context.Context, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// Projects reads the project, for its PRD.
type Projects interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error)
}

// Store is the task storage as the review needs it. Settle is a compare-and-set
// on the pending review of one run, so a repeated delivery or a late result can
// never apply twice.
type Store interface {
	SettlePRDReview(ctx context.Context, taskID bson.ObjectID, gen string, to *taskmodel.PRDReview) (bool, error)
	MarkPRDReviewApplied(ctx context.Context, taskID bson.ObjectID, gen string) error
}

// Budget is the tenant's daily allowance of model calls, shared by first
// reviews and second looks. Reserve takes one slot for a holder atomically
// (false when the day is full); asking again with the same holder keeps the one
// slot. Release gives that holder's slot back and is harmless when repeated.
type Budget interface {
	Reserve(ctx context.Context, day time.Time, limit int, holder string) (bool, error)
	Release(ctx context.Context, day time.Time, holder string) error
}

// ReviewHolder names the slot of the first review of one task: the task and the
// review run (Gen) that Temporal retries under the same input, and a new review
// of the same task has a new Gen.
func ReviewHolder(taskID, gen string) string { return "review:" + taskID + ":" + gen }

// RecheckHolder names the slot of a second look: the task and the PRD version
// it is judged against, so the next sweep's retry of the same look is the same
// holder and a later PRD change is a new one.
func RecheckHolder(taskID string, prdAt time.Time) string {
	return "recheck:" + taskID + ":" + prdAt.UTC().Format(time.RFC3339Nano)
}

// SweepStore is what the second look and the digest need beyond Store. The
// first two spans tenants (the worker has none) and return only ids; the rest
// run with the tenant set on ctx.
type SweepStore interface {
	PRDReviewedProjects(ctx context.Context) ([]taskmodel.PRDReviewProject, error)
	StalePRDReviews(ctx context.Context, projectID bson.ObjectID, prdAt time.Time, limit int64) ([]*taskmodel.Task, error)
	ProposePRDReview(ctx context.Context, taskID bson.ObjectID, gen string, p *taskmodel.PRDProposal) (bool, error)
	PRDReviewedSince(ctx context.Context, since time.Time) ([]*taskmodel.Task, error)
}

// Inbox puts the digest where the owner looks first: the inbox of one tenant.
// Add is idempotent for one key, so a repeated run adds nothing.
type Inbox interface {
	Add(ctx context.Context, key, text string) error
}
