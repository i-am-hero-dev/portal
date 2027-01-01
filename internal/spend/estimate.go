package spend

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend/model"
)

// ProjectRef names a project of a tenant.
type ProjectRef struct {
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
}

// EstimateStore is what the waiter counts the estimates from and keeps them in
// (spend storage). ClosedTasks and Put take the tenant from ctx.
type EstimateStore interface {
	// ProjectsWithTiers lists the projects of all tenants that have a done task with a tier.
	ProjectsWithTiers(ctx context.Context) ([]ProjectRef, error)
	ClosedTasks(ctx context.Context, projectID bson.ObjectID) ([]model.ClosedTask, error)
	Put(ctx context.Context, estimates []model.Estimate) error
	// DropBefore deletes the estimates of all tenants counted before at, but
	// those of the projects in keep.
	DropBefore(ctx context.Context, at time.Time, keep []bson.ObjectID) error
}

// EstimateReader is what the task page and MCP get_task use.
type EstimateReader interface {
	// Estimates returns the stored estimates of the tiers, in the order of
	// tiers, each with at most tasks of its newest tasks. A tier no done task
	// had is returned empty. The caller has already checked access to the project.
	Estimates(ctx context.Context, projectID bson.ObjectID, tiers []string, tasks int) ([]model.Estimate, error)
}
