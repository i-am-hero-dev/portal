package wire

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventstore "iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// AllProjects lists the projects of every tenant, without the deleted ones.
type AllProjects interface {
	ListAllProjects(ctx context.Context) ([]*projectmodel.Project, error)
}

// RepoUses tells which projects take their tiers from which repo, across all
// tenants, by the same rule as everywhere else (ProjectReposFor). It is for
// background jobs only.
type RepoUses struct {
	projects AllProjects
	repos    projectRepos
}

// NewRepoUses reads over ses.
func NewRepoUses(ses *mg.Session, projects AllProjects) *RepoUses {
	return NewRepoUsesOver(runnerstore.NewDefaultStorage(ses), eventstore.NewMongoStorage(ses), projects)
}

// NewRepoUsesOver is NewRepoUses over the given stores.
func NewRepoUsesOver(rows DefaultRows, routes TenantRoutes, projects AllProjects) *RepoUses {
	return &RepoUses{projects: projects, repos: newProjectRepos(rows, routes)}
}

// List returns every project that has a repo.
func (u *RepoUses) List(ctx context.Context) ([]tasktier.RepoUse, error) {
	all, err := u.projects.ListAllProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return u.of(ctx, all)
}

// ListTenant returns the projects of ctx's tenant that have a repo. Trouble with
// another tenant's data does not matter to it.
func (u *RepoUses) ListTenant(ctx context.Context) ([]tasktier.RepoUse, error) {
	all, err := u.projects.ListAllProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	id := tenant.MustGet(ctx)
	return u.of(ctx, slices.DeleteFunc(slices.Clone(all), func(p *projectmodel.Project) bool { return p.TenantID != id }))
}

func (u *RepoUses) of(ctx context.Context, all []*projectmodel.Project) ([]tasktier.RepoUse, error) {
	byTenant := map[string][]bson.ObjectID{}
	for _, p := range all {
		if p.TenantID != "" {
			byTenant[p.TenantID] = append(byTenant[p.TenantID], p.ID)
		}
	}
	var out []tasktier.RepoUse
	for id, projects := range byTenant {
		repos, err := u.repos.ProjectReposFor(tenant.Set(ctx, id), projects)
		if err != nil {
			return nil, err
		}
		for _, pid := range projects {
			if repo := repos[pid]; repo != "" {
				out = append(out, tasktier.RepoUse{TenantID: id, ProjectID: pid, Repo: repo})
			}
		}
	}
	return out, nil
}
