package apps

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// briefReader reads projects without their long texts. The session pages get no
// other way to the projects, so none of them can read a PRD or a description.
type briefReader interface {
	BriefByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error)
	BriefByTenant(ctx context.Context) ([]*projectmodel.Project, error)
}

// projectStuckLimits gives the Sessions page each project's silence limit,
// read from the tenant's projects in one query per page.
type projectStuckLimits struct{ store briefReader }

func (p projectStuckLimits) StuckLimits(ctx context.Context) (func(string) time.Duration, error) {
	projects, err := p.store.BriefByTenant(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects for stuck limits: %w", err)
	}
	m := make(map[string]time.Duration, len(projects))
	for _, pr := range projects {
		m[pr.Key] = model.StuckAfterFor(pr.Settings.StuckAfterMinutes)
	}
	return func(key string) time.Duration {
		if d, ok := m[key]; ok {
			return d
		}
		return model.DefaultStuckAfter
	}, nil
}

// briefProjects gives the session pages and the folder rules the projects
// without their long texts, in the same tenant and area scope as the project
// service.
type briefProjects struct{ store briefReader }

func (p briefProjects) GetByID(ctx context.Context, id string) (*projectmodel.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	return p.store.BriefByID(ctx, oid)
}

func (p briefProjects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return p.store.BriefByTenant(ctx)
}

// projectKeys gives the Sessions page the names of the projects whose
// orchestrators use a session.
type projectKeys struct{ store briefReader }

func (p projectKeys) ProjectKeys(ctx context.Context) (map[bson.ObjectID]string, error) {
	projects, err := p.store.BriefByTenant(ctx)
	if err != nil {
		return nil, fmt.Errorf("list project keys for sessions: %w", err)
	}
	keys := make(map[bson.ObjectID]string, len(projects))
	for _, pr := range projects {
		keys[pr.ID] = pr.Key
	}
	return keys, nil
}

// tenantRunnersSeen gives the Sessions page when each of the tenant's machines
// had a runner last call the hub.
type tenantRunnersSeen struct{ store activeRunners }

func (t tenantRunnersSeen) RunnersSeen(ctx context.Context) (map[string]time.Time, error) {
	runners, err := t.store.FindActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners for sessions: %w", err)
	}
	return runnermodel.SeenByMachine(runners), nil
}
