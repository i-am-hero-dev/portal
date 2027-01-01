package wire

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// DefaultRows reads the run defaults of projects.
type DefaultRows interface {
	ForProject(ctx context.Context, projectID bson.ObjectID) (*runnermodel.RunDefault, error)
	ForProjects(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*runnermodel.RunDefault, error)
}

// TenantRoutes lists every routing rule of the tenant.
type TenantRoutes interface {
	ListRoutes(ctx context.Context) ([]agentmodel.Route, error)
}
