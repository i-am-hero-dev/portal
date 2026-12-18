// Package project provides project management domain types and interfaces.
package project

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrProjectNotFound     = errx.NotFound("project not found")
	ErrProjectNameRequired = errx.Validation("project name is required")
	ErrProjectNameTooLong  = errx.Validation("project name must be 100 characters or less")
	ErrStatusInUse         = errx.Validation("cannot remove status that is used by existing tasks")
)

// DeleteHook cleans up the data another domain keeps for a project, once the
// project is deleted. Hooks are best effort: the project is already deleted.
type DeleteHook interface {
	OnProjectDeleted(ctx context.Context, projectID bson.ObjectID) error
}

// BillingChecker checks billing limits before operations.
type BillingChecker interface {
	CheckProjectLimit(ctx context.Context) error
}

// CreateInput holds the data needed to create a project.
type CreateInput struct {
	Name        string
	Description string
	// Area is the area of responsibility; an area-limited token must pass
	// one of its areas (or nothing, when it has exactly one).
	Area string
}

// UpdateInput holds the data for updating a project.
// Nil pointers leave the field unchanged.
type UpdateInput struct {
	Name            *string
	Description     *string
	Overview        *string // current state, markdown; "" clears
	Type            *string // parallel | sequential | single_action
	Status          *string // active | on_hold | dropped | done
	Area            *string // "" clears
	ReviewEveryDays *int    // 1..365
}

// AreaCount is one area with the number of projects in it. Areas are not
// stored on their own; an area exists while a project uses it.
type AreaCount struct {
	Name     string
	Projects int
}

// Service defines the project business logic.
type Service interface {
	Create(ctx context.Context, input *CreateInput) (*model.Project, error)
	GetByID(ctx context.Context, id string) (*model.Project, error)
	List(ctx context.Context) ([]*model.Project, error)
	Update(ctx context.Context, id string, input *UpdateInput) (*model.Project, error)
	Delete(ctx context.Context, id string) error

	// UpdateWorkflow replaces the project's status workflow after validating
	// the new workflow and checking that no tasks use removed statuses.
	UpdateWorkflow(ctx context.Context, projectID string, workflow *taskmodel.StatusWorkflow) error
	// MarkReviewed records that the user reviewed the project now.
	MarkReviewed(ctx context.Context, projectID string) (*model.Project, error)

	// Areas lists the distinct area names in use, sorted.
	Areas(ctx context.Context) ([]string, error)
	// AreaCounts lists the areas in use with their project counts.
	AreaCounts(ctx context.Context) ([]AreaCount, error)
	// RenameArea moves all projects of one area to another name.
	RenameArea(ctx context.Context, from, to string) (int, error)
	// ProjectIDsInAreas resolves areas to project ids (area-scoped tokens).
	ProjectIDsInAreas(ctx context.Context, areas []string) ([]bson.ObjectID, error)
}

// Storage defines the project persistence operations.
type Storage interface {
	Create(ctx context.Context, project *model.Project) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Project, error)
	FindByTenant(ctx context.Context) ([]*model.Project, error)
	// ListAllProjects returns ALL active projects across all tenants.
	// No tenant isolation — used only by Temporal cron activities for
	// cross-tenant stale detection scans.
	ListAllProjects(ctx context.Context) ([]*model.Project, error)
	Update(ctx context.Context, project *model.Project) error
	SoftDelete(ctx context.Context, id bson.ObjectID) error
	CountByTenant(ctx context.Context) (int64, error)
	EnsureIndexes(ctx context.Context) error
}
