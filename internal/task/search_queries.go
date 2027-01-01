package task

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// MaxSearchCandidates caps the tasks a search reads to rank: enough for a
// page of hits after ranking, small enough to answer within the request
// budget however many tasks the account has.
const MaxSearchCandidates = 300

// SearchQueries picks the tasks a free-text search ranks. It is a separate
// interface from Service so the many Service stubs need no new method, like
// LinkQueries.
type SearchQueries interface {
	// Candidates returns at most MaxSearchCandidates tasks of the caller's
	// tenant and area scope that share a word or stem with query (open and
	// closed, never deleted), newest change first. A query with no usable
	// word gives none; one that names a status ("status:hold") gives only
	// tasks with it.
	Candidates(ctx context.Context, query string) ([]*model.Task, error)
	// OpenCandidates matches title words against open tasks in the project before the cap.
	OpenCandidates(ctx context.Context, projectID bson.ObjectID, title string) ([]*model.Task, error)
	// ByKeys returns the tasks with these keys ("DEMO-12") in the caller's
	// scope, deleted ones left out, in one query; keys with no task are
	// simply absent.
	ByKeys(ctx context.Context, keys []string) ([]*model.Task, error)
	// ByIDs returns the tasks with these ids in the caller's scope in the
	// order of ids, deleted and unknown ones left out, in one query.
	ByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error)
}

// SearchStorage is the storage side of SearchQueries.
type SearchStorage interface {
	FindTaskStates(ctx context.Context, keys []string, ids []bson.ObjectID) ([]*model.Task, error)
	// FindStartedReviews returns the tasks on which one of these reviews was started,
	// with their review records only.
	FindStartedReviews(ctx context.Context, reviewIDs []bson.ObjectID) ([]*model.Task, error)
	FindSearchCandidates(ctx context.Context, exact, prefixes []string, status string, limit int) ([]*model.Task, error)
	FindOpenCandidates(ctx context.Context, projectID bson.ObjectID, exact, prefixes []string, limit int) ([]*model.Task, error)
	FindByKeys(ctx context.Context, keys []string) ([]*model.Task, error)
	FindByIDsScoped(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error)
}
