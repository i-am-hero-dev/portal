package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// tenants names the ones that are not personal: "shared" or "unknown".
type tenants map[string]string

func (m tenants) IsPersonal(_ context.Context, tenantID string) (bool, error) {
	if m[tenantID] == "unknown" {
		return false, errors.New("no registry row")
	}
	return m[tenantID] == "", nil
}

// liveProjects holds projects by tenant.
type liveProjects map[string]*projectmodel.Project

func (l liveProjects) FindByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
	if p := l[tenant.MustGet(ctx)]; p != nil && p.ID == id {
		return p, nil
	}
	return nil, project.ErrProjectNotFound
}

// A shared tenant ("team") gets the issues and PRs of the repos
// of its own live projects only; a personal tenant gets all of them. Both are
// bound to one installation here to see them side by side.
func TestService_Inbox_SharedTenantTakesOnlyReposOfItsProjects(t *testing.T) {
	pid := bson.NewObjectID()
	deleted := utc.Now()
	added := func(by, tenantID, repo string) eventmodel.Route {
		return eventmodel.Route{TenantID: tenantID, ProjectID: pid, Kind: eventmodel.RouteGitRemote, Pattern: "github.com/" + repo, AddedBy: by}
	}
	route := func(tenantID, repo string) eventmodel.Route { return added("alice", tenantID, repo) }
	tests := []struct {
		name    string
		routes  routes
		project *projectmodel.Project
		shared  int
	}{
		{"in no project", nil, nil, 0},
		{"in a project", routes{route("team", "acme/portal")}, &projectmodel.Project{ID: pid}, 1},
		{"another member added it", routes{added("bob", "team", "acme/portal")}, &projectmodel.Project{ID: pid}, 0},
		{"nobody on record added it", routes{added("", "team", "acme/portal")}, &projectmodel.Project{ID: pid}, 0},
		{"another repo is in the project", routes{route("team", "acme/other")}, &projectmodel.Project{ID: pid}, 0},
		{"in a project of the personal tenant", routes{route("u1", "acme/portal")}, &projectmodel.Project{ID: pid}, 0},
		{"in a deleted project", routes{route("team", "acme/portal")}, &projectmodel.Project{ID: pid, DeletedAt: &deleted}, 0},
		{"the project is gone", routes{route("team", "acme/portal")}, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inbox := &recInbox{items: map[string][]string{}}
			svc, err := New(Config{
				Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Inbox: inbox, Routes: tt.routes,
				Installs: installs{heroInstall: {"team", "u1"}}, Tenants: tenants{"team": "shared"}, Projects: liveProjects{"team": tt.project},
			})
			require.NoError(t, err)
			ctx := context.Background()
			require.NoError(t, svc.Issue(ctx, delivery.Issue{Installation: heroInstall, Action: "opened", Repo: "Acme/Portal", Number: 1, Author: "bob"}))
			assert.Len(t, inbox.items["team"], tt.shared, "issue")
			assert.Len(t, inbox.items["u1"], 1, "the personal tenant gets every repo")
			require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Action: "opened", Repo: "Acme/Portal", Number: 2, Author: "bob"}))
			assert.Len(t, inbox.items["team"], 2*tt.shared, "pull request")
			assert.Len(t, inbox.items["u1"], 2)
		})
	}
}

// When it is not known whether a tenant is shared, nobody gets the item: the
// webhook fails, and the redelivery adds it once.
func TestService_Inbox_NothingIsCapturedWhenATenantCannotBeRead(t *testing.T) {
	inbox := &recInbox{items: map[string][]string{}}
	svc, err := New(Config{
		Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Inbox: inbox, Routes: routes{},
		Installs: installs{heroInstall: {"u1", "team"}}, Tenants: tenants{"team": "unknown"}, Projects: liveProjects{},
	})
	require.NoError(t, err)
	require.Error(t, svc.Issue(context.Background(), delivery.Issue{Installation: heroInstall, Action: "opened", Repo: "acme/portal", Number: 1, Author: "bob"}))
	assert.Empty(t, inbox.items)
}

// The same for a repo whose connection owner's tick cannot be read.
func TestService_Inbox_NothingIsCapturedWhenTheTickCannotBeRead(t *testing.T) {
	pid := bson.NewObjectID()
	inbox := &recInbox{items: map[string][]string{}}
	svc, err := New(Config{
		Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Inbox: inbox,
		Routes:   routes{{TenantID: "team", ProjectID: pid, Kind: eventmodel.RouteGitRemote, Pattern: "github.com/acme/broken"}},
		Installs: installs{heroInstall: {"u1", "team"}}, Tenants: tenants{"team": "shared"}, Projects: liveProjects{"team": {ID: pid}},
	})
	require.NoError(t, err)
	require.ErrorContains(t, svc.Issue(context.Background(), delivery.Issue{Installation: heroInstall, Action: "opened", Repo: "acme/broken", Number: 1, Author: "bob"}), "cannot be read")
	assert.Empty(t, inbox.items)
}

func TestConfig_InboxNeedsTenantsAndProjects(t *testing.T) {
	_, err := New(Config{Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Routes: routes{}, Installs: installs{}, Inbox: &recInbox{}})
	require.ErrorContains(t, err, "tenants and projects")
}
