package temporal

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	sdktemporal "go.temporal.io/sdk/temporal"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

// Counter counts one project of the tenant in ctx and stores its row (pace service).
type Counter interface {
	Count(ctx context.Context, projectID bson.ObjectID) error
}

// Projects lists what is counted, without deleted projects (project storage).
type Projects interface {
	ListAllProjects(ctx context.Context) ([]*projectmodel.Project, error)
	// BriefByTenant returns those of the tenant in ctx.
	BriefByTenant(ctx context.Context) ([]*projectmodel.Project, error)
}

// Activity holds what the workflows work with. All fields are required.
type Activity struct {
	Projects Projects
	Counter  Counter
	Start    func(ctx context.Context, tenantID string) error
}

// Count counts every project of the tenant. One that fails does not keep the others from
// being counted; the retry counts all again, which only makes their rows newer.
func (a *Activity) Count(ctx context.Context, in Input) error {
	if in.TenantID == "" { // the storages would refuse it with a panic
		return sdktemporal.NewNonRetryableApplicationError("pace: no tenant", "InvalidInput", nil)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	projects, err := a.Projects.BriefByTenant(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, p := range projects {
		activity.RecordHeartbeat(ctx)
		if err := a.Counter.Count(ctx, p.ID); err != nil {
			failed = append(failed, fmt.Errorf("count the pace of project %s: %w", p.ID.Hex(), err))
		}
	}
	return errors.Join(failed...)
}

// StartAll starts the count of every tenant that has a project.
func (a *Activity) StartAll(ctx context.Context) error {
	projects, err := a.Projects.ListAllProjects(ctx)
	if err != nil {
		return err
	}
	var failed []error
	started := map[string]bool{"": true}
	for _, p := range projects {
		if started[p.TenantID] {
			continue
		}
		started[p.TenantID] = true
		if err := a.Start(ctx, p.TenantID); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}
