package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// CommentService defines the comment business logic.
type CommentService interface {
	// Create adds a plain note (type "note").
	Create(ctx context.Context, taskID, body string) (*model.Comment, error)
	// CreateTyped adds a comment of the given type (note, progress, blocker,
	// review, decision, design, system). The author is taken from the context actor.
	CreateTyped(ctx context.Context, taskID, body, commentType string) (*model.Comment, error)
	// AskOnce adds the decision comment that iamhero asks about the comment about, or
	// returns the one that is there: calls at the same time, also from two processes,
	// get the same comment.
	AskOnce(ctx context.Context, taskID string, about bson.ObjectID, body string) (*model.Comment, error)
	// CreateReport adds an agent progress report (type "report") with its
	// structured fields; the body is the report as markdown.
	CreateReport(ctx context.Context, taskID string, r *model.Report) (*model.Comment, error)
	// CreateReview adds a review (type "review") with its
	// markdown as the body.
	CreateReview(ctx context.Context, taskID string, r *model.Review) (*model.Comment, error)
	// SetReviewSHA records which commit a stored review is about. Call it only
	// for a verdict that ended its own review.
	SetReviewSHA(ctx context.Context, commentID bson.ObjectID, sha string) error
	// SetReviewLate marks a stored review as the answer to a review that was over.
	SetReviewLate(ctx context.Context, commentID bson.ObjectID) error
	// SetReviewTakesBack records that a stored back takes back the reviewer's own ok
	// on the commit sha, given in a review that was over.
	SetReviewTakesBack(ctx context.Context, commentID bson.ObjectID, sha string) error
	// SetReviewFollowUpTask names on a settled review its follow-up task, in body too.
	SetReviewFollowUpTask(ctx context.Context, commentID bson.ObjectID, key, body string) error
	ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error)
	// CountNotByUserSince counts comments by agents or the system after since (tab badge).
	CountNotByUserSince(ctx context.Context, taskID string, since time.Time) (int, error)
	Delete(ctx context.Context, commentID string) error
	// MoveToTask moves all comments to toID, marked MergedFrom fromKey (merge); returns how many.
	MoveToTask(ctx context.Context, fromID, toID, fromKey string) (int64, error)
}
