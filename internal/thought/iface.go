// Package thought provides thought capture domain types and interfaces.
// Thoughts represent captured ideas that can evolve through a lifecycle
// (raw -> sprouting -> crystallized) and eventually become actionable tasks.
package thought

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrThoughtNotFound     = errx.NotFound("thought not found")
	ErrInvalidID           = errx.Validation("invalid thought ID format")
	ErrInvalidProjectID    = errx.Validation("invalid project ID format")
	ErrContentRequired     = errx.Validation("thought content is required")
	ErrInvalidSource       = errx.Validation("invalid thought source: must be one of chat, telegram, web")
	ErrInvalidStatus       = errx.Validation("invalid thought status")
	ErrInvalidTransition   = errx.Validation("invalid status transition: thoughts can only move forward (raw -> sprouting -> crystallized)")
	ErrAlreadyCrystallized = errx.Validation("thought is already crystallized")
	ErrThoughtExists       = errx.Conflict("this thought is captured already")
	ErrTaskKeyRequired     = errx.Validation("task key is required for crystallization")
)

// CreateInput holds the data needed to create a thought.
type CreateInput struct {
	// ID makes a repeated call safe: the second one gets ErrThoughtExists, also after
	// the thought was deleted. Zero: a new one.
	ID        bson.ObjectID
	ProjectID string
	Content   string
	Source    model.ThoughtSource
	Tags      []string
}

// Service defines the thought business logic.
type Service interface {
	Create(ctx context.Context, input *CreateInput) (*model.Thought, error)
	GetByID(ctx context.Context, id string) (*model.Thought, error)
	ListByProject(ctx context.Context, projectID string) ([]*model.Thought, error)
	UpdateStatus(ctx context.Context, id string, newStatus model.ThoughtStatus) (*model.Thought, error)
	// UpdateContent replaces the text of a not yet processed thought.
	UpdateContent(ctx context.Context, id, content string) (*model.Thought, error)
	CrystallizeToTask(ctx context.Context, thoughtID, taskKey string) (*model.Thought, error)
	// ListInbox returns unprocessed thoughts (not crystallized) of the user,
	// from every project and from no project, newest first.
	ListInbox(ctx context.Context) ([]*model.Thought, error)
	Delete(ctx context.Context, id string) error
}

// Storage defines the thought persistence operations.
type Storage interface {
	Create(ctx context.Context, thought *model.Thought) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Thought, error)
	FindByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Thought, error)
	// FindUnprocessed returns the tenant's non-crystallized, non-deleted thoughts.
	FindUnprocessed(ctx context.Context, limit int64) ([]*model.Thought, error)
	Update(ctx context.Context, thought *model.Thought) error
	SoftDelete(ctx context.Context, id bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}
