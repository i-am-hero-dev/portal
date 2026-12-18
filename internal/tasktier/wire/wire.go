// Package wire builds the task tier service for the two processes that need
// it, the hub (screens, MCP, closing) and the waiter (auto-merge), so both read
// the same storages and the same project-repo rule.
package wire

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventstore "iamhero.dev/internal/agentevent/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierstore "iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/mg"
)

// Build creates the service over ses. files reads .iamhero/tier.yaml; nil
// means the repo level is skipped and sets resolve from the project and user.
func Build(ctx context.Context, ses *mg.Session, files tasktier.Files, log *zap.Logger) (*tiersvc.Service, error) {
	sets, reads := tierstore.NewSetStorage(ses), tierstore.NewReadStorage(ses)
	if err := sets.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure task tier set indexes: %w", err)
	}
	if err := reads.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure task tier read indexes: %w", err)
	}
	svc, err := tiersvc.New(tiersvc.Config{
		Sets: sets, Reads: reads, Files: files,
		Repos:  projectRepos{store: runnerstore.NewDefaultStorage(ses), routes: routeLister{eventstore.NewMongoStorage(ses)}},
		Tasks:  taskstore.NewMongoStorage(ses, log),
		Logger: log.Named("tasktier"),
	})
	if err != nil {
		return nil, fmt.Errorf("init task tier service: %w", err)
	}
	return svc, nil
}

// projectRepos answers "which repo has this project" by the rule runs use
// (tags.EffectiveRepo): the default repo from the run defaults, else the
// project's only confirmed repo, else none (also with several and no default).
// A project whose only repo was never made the default still has tiers.
type projectRepos struct {
	store  *runnerstore.DefaultStorage
	routes tags.RouteLister
}

func (d projectRepos) ProjectRepo(ctx context.Context, projectID bson.ObjectID) (string, error) {
	def := ""
	row, err := d.store.ForProject(ctx, projectID)
	switch {
	case errors.Is(err, runnerstore.ErrNoRunDefault):
	case err != nil:
		return "", fmt.Errorf("run defaults: %w", err)
	default:
		def = row.DefaultRepo
	}
	c, err := tags.EffectiveRepo(ctx, d.routes, projectID.Hex(), def)
	if err != nil {
		return "", fmt.Errorf("project repo: %w", err)
	}
	return c.Repo, nil
}

// routeLister lists one project's routing rules from the routes storage, for
// processes that have no route service (the waiter).
type routeLister struct{ store *eventstore.MongoStorage }

func (l routeLister) ListRoutes(ctx context.Context, projectID string) (*agentevent.RouteList, error) {
	pid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, fmt.Errorf("project id: %w", err)
	}
	all, err := l.store.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	out := &agentevent.RouteList{}
	for i := range all {
		if all[i].ProjectID == pid {
			out.Routes = append(out.Routes, all[i])
		}
	}
	return out, nil
}
