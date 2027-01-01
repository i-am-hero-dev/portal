package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

// Tenants says whether a tenant is one person's own. A tenant it does not know
// is an error, never a guess.
type Tenants interface {
	IsPersonal(ctx context.Context, tenantID string) (bool, error)
}

// Projects reads a project of the tenant of ctx, a deleted one included.
type Projects interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error)
}

// inboxTenants keeps the tenants whose inbox takes new issues and PRs of a
// repo the installation covers.
// A personal tenant takes every repo the App is installed on: a repo is often
// linked to a project only later. The inbox of a shared tenant is read by all
// its members, so it takes only repos of its projects, and of those only what
// the member who connected GitHub agreed to: any member can add a repo.
//
// It answers for all tenants before anything is captured: an error makes the
// webhook fail, and a redelivery must not add the item a second time.
func (s *Service) inboxTenants(ctx context.Context, bound []string, installation int64, repo string) ([]string, error) {
	out := make([]string, 0, len(bound))
	for _, tid := range bound {
		takes, err := s.cfg.Tenants.IsPersonal(ctx, tid)
		if err != nil {
			return nil, fmt.Errorf("kind of tenant %s: %w", tid, err)
		}
		if !takes {
			if takes, err = s.sharedInProject(tenant.Set(ctx, tid), installation, repo); err != nil {
				return nil, err
			}
		}
		if takes {
			out = append(out, tid)
		}
	}
	return out, nil
}

// sharedInProject reports whether a project of the tenant of ctx has the repo
// and the connection's owner shares its issues with the other members. A repo
// proposed by an agent does not count until a person confirms it
// (RoutesByRemote leaves it out), nor does one of a deleted project: its rules
// go right after it, and that cleanup can fail.
func (s *Service) sharedInProject(ctx context.Context, installation int64, repo string) (bool, error) {
	routes, err := s.cfg.Routes.RoutesByRemote(ctx, eventmodel.NormalizeRemote("https://github.com/"+repo))
	if err != nil {
		return false, fmt.Errorf("projects of repo %s: %w", repo, err)
	}
	for i := range routes {
		if routes[i].TenantID != tenant.Get(ctx) {
			continue
		}
		p, err := s.cfg.Projects.FindByID(ctx, routes[i].ProjectID)
		if errors.Is(err, project.ErrProjectNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("project of repo %s: %w", repo, err)
		}
		if p.DeletedAt != nil {
			continue
		}
		shared, err := s.cfg.Installs.SharesIssues(ctx, installation, repo, &ghinstall.Use{
			TenantID: routes[i].TenantID, PersonID: routes[i].AddedBy, ProjectID: p.ID,
		})
		if err != nil || shared {
			return shared, err
		}
	}
	return false, nil
}
