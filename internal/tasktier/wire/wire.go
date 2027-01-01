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
	agentmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierstore "iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/mg"
)

// Build creates the service over ses. repoFiles says that the GitHub App is
// configured, so the waiter reads .iamhero/tier.yaml; without it the repo level
// is skipped and sets resolve from the project and user.
func Build(ctx context.Context, ses *mg.Session, repoFiles bool, log *zap.Logger) (*tiersvc.Service, error) {
	sets, reads := tierstore.NewSetStorage(ses), tierstore.NewReadStorage(ses)
	if err := sets.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure task tier set indexes: %w", err)
	}
	if err := reads.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure task tier read indexes: %w", err)
	}
	svc, err := tiersvc.New(tiersvc.Config{
		Sets: sets, Reads: reads, RepoFiles: repoFiles,
		Repos:  newProjectRepos(runnerstore.NewDefaultStorage(ses), eventstore.NewMongoStorage(ses)),
		Tasks:  taskstore.NewMongoStorage(ses, log),
		Logger: log.Named("tasktier"),
	})
	if err != nil {
		return nil, fmt.Errorf("init task tier service: %w", err)
	}
	return svc, nil
}

// NewRefresher creates what reads the repo files and stores them for Build's
// service. Only the waiter has it. changed (may be nil) hears of every project
// whose answer changed.
func NewRefresher(ses *mg.Session, files tasktier.Files, changed func(context.Context, string, bson.ObjectID), log *zap.Logger) (*tiersvc.Refresher, error) {
	return tiersvc.NewRefresher(tiersvc.RefresherConfig{Reads: tierstore.NewReadStorage(ses), Repos: ProjectRepos(ses), Files: files, Changed: changed, Logger: log.Named("tasktier")})
}

// projectRepos answers "which repo has this project" by the rule runs use
// (tags.EffectiveRepo): the default repo from the run defaults, else the
// project's only confirmed repo, else none (also with several and no default).
// A project whose only repo was never made the default still has tiers.
type projectRepos struct {
	store  DefaultRows
	routes tags.RouteLister
	// allRoutes lists every rule of the tenant, for ProjectReposFor.
	allRoutes func(context.Context) ([]agentmodel.Route, error)
}

// ProjectRepos is the same answer for other packages that read a file of the
// project's repo.
func ProjectRepos(ses *mg.Session) tasktier.ProjectRepos {
	return ProjectReposOver(runnerstore.NewDefaultStorage(ses), eventstore.NewMongoStorage(ses))
}

// ProjectReposOver is ProjectRepos over the given stores.
func ProjectReposOver(rows DefaultRows, routes TenantRoutes) tasktier.ProjectRepos {
	return newProjectRepos(rows, routes)
}

func newProjectRepos(store DefaultRows, routes TenantRoutes) projectRepos {
	return projectRepos{store: store, routes: routeLister{routes}, allRoutes: routes.ListRoutes}
}

func (d projectRepos) ProjectRepo(ctx context.Context, projectID bson.ObjectID) (string, error) {
	c, err := d.choice(ctx, projectID)
	return c.Repo, err
}

// choice is the project's repo, or why there is none.
func (d projectRepos) choice(ctx context.Context, projectID bson.ObjectID) (tags.RepoChoice, error) {
	def := ""
	row, err := d.store.ForProject(ctx, projectID)
	switch {
	case errors.Is(err, runnerstore.ErrNoRunDefault):
	case err != nil:
		return tags.RepoChoice{}, fmt.Errorf("run defaults: %w", err)
	default:
		def = row.DefaultRepo
	}
	c, err := tags.EffectiveRepo(ctx, d.routes, projectID.Hex(), def)
	if err != nil {
		return tags.RepoChoice{}, fmt.Errorf("project repo: %w", err)
	}
	return c, nil
}

// routeLister lists one project's routing rules from the routes storage, for
// processes that have no route service (the waiter).
type routeLister struct{ store TenantRoutes }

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

// ConfirmedRepos lists the confirmed repos of a project, lower-case owner/name,
// for a process that has no route service.
func ConfirmedRepos(ses *mg.Session) func(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	routes := routeLister{eventstore.NewMongoStorage(ses)}
	return func(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
		return tags.ProjectRepos(ctx, routes, projectID.Hex())
	}
}
