package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// run tokens never call the repo tools; every other token and the session pass this wall.
func TestRefuseRunToken(t *testing.T) {
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1"})
	err := refuseRunToken(run, "add_repo")
	require.Error(t, err)
	require.Equal(t, 403, errx.HTTPStatus(err))
	for name, tok := range map[string]*model.Token{
		"agent token":     {Name: "claude", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}},
		"assistant token": {Name: "assistant", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}},
		"user token":      {Name: "laptop", ActorType: "user", Scopes: []string{model.ScopeTasksWrite}},
	} {
		require.NoError(t, refuseRunToken(tokenhandlers.WithToken(context.Background(), tok), "add_repo"), name)
	}
	require.NoError(t, refuseRunToken(context.Background(), "add_repo"), "session")
}

// fakeProjects lists one project; the rest of project.Service is not used.
type fakeProjects struct {
	project.Service
	p *projectmodel.Project
}

func (f fakeProjects) List(context.Context) ([]*projectmodel.Project, error) {
	return []*projectmodel.Project{f.p}, nil
}

// fakeRepos records which add path was taken: AddRepo (confirmed) or ProposeRepo (pending).
type fakeRepos struct {
	routes   []eventmodel.Route
	proposed string
}

func (f *fakeRepos) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return &agentevent.RouteList{Routes: f.routes}, nil
}

func (f *fakeRepos) AddRepo(_ context.Context, _, remote, label string) (*eventmodel.Route, int, error) {
	r := eventmodel.Route{Kind: eventmodel.RouteGitRemote, Pattern: eventmodel.NormalizeRemote(remote), Label: label}
	f.routes = append(f.routes, r)
	return &r, 4, nil
}

func (f *fakeRepos) ProposeRepo(_ context.Context, _, remote, label, by string) (*eventmodel.Route, error) {
	r := eventmodel.Route{Kind: eventmodel.RouteGitRemote, Pattern: eventmodel.NormalizeRemote(remote), Label: label,
		Status: eventmodel.RouteStatusPending, ProposedBy: by}
	f.routes = append(f.routes, r)
	f.proposed = by
	return &r, nil
}

func (f *fakeRepos) RemoveRepo(_ context.Context, _, remote string) error {
	want := eventmodel.NormalizeRemote(remote)
	for i := range f.routes {
		if f.routes[i].Pattern == want {
			f.routes = append(f.routes[:i], f.routes[i+1:]...)
			return nil
		}
	}
	return agentevent.ErrRouteNotFound
}

func newRepoServer() (*Server, *fakeRepos) {
	repos := &fakeRepos{}
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	return &Server{cfg: Config{Projects: fakeProjects{p: proj}, Repos: repos}}, repos
}

// HERO-271: a token adds a repo as pending (and nothing is linked); the owner's session adds it confirmed.
func TestAddRepo_TokenIsPendingSessionIsConfirmed(t *testing.T) {
	s, repos := newRepoServer()
	tok := &model.Token{Name: "MCP · Claude Code", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}}
	_, out, err := s.addRepo(tokenhandlers.WithToken(context.Background(), tok), nil, AddRepoIn{ProjectKey: "HERO", Remote: "git@github.com:a/b.git", Label: "app"})
	require.NoError(t, err)
	require.Equal(t, "MCP · Claude Code", repos.proposed)
	require.Len(t, out.Repos, 1)
	require.Equal(t, "pending", out.Repos[0].Status)
	require.Equal(t, "MCP · Claude Code", out.Repos[0].ProposedBy)
	require.Zero(t, out.Linked)

	_, out, err = s.addRepo(context.Background(), nil, AddRepoIn{ProjectKey: "HERO", Remote: "github.com/c/d"})
	require.NoError(t, err)
	require.Len(t, out.Repos, 2)
	require.Equal(t, "confirmed", out.Repos[1].Status)
	require.Equal(t, 4, out.Linked)
}

func TestAddRepo_RunTokenRefused(t *testing.T) {
	s, repos := newRepoServer()
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", Scopes: []string{model.ScopeTasksWrite}})
	_, _, err := s.addRepo(run, nil, AddRepoIn{ProjectKey: "HERO", Remote: "github.com/a/b"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	require.Empty(t, repos.routes)
}

// remove_repo is open to tokens again, for a pending and a confirmed repo.
func TestRemoveRepo_TokenRemovesPendingAndConfirmed(t *testing.T) {
	s, repos := newRepoServer()
	repos.routes = []eventmodel.Route{
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/pending", Status: eventmodel.RouteStatusPending},
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/confirmed"},
	}
	ctx := tokenhandlers.WithToken(context.Background(), &model.Token{Name: "claude", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}})
	_, out, err := s.removeRepo(ctx, nil, RemoveRepoIn{ProjectKey: "HERO", Remote: "https://github.com/a/pending"})
	require.NoError(t, err)
	require.Len(t, out.Repos, 1)
	_, out, err = s.removeRepo(ctx, nil, RemoveRepoIn{ProjectKey: "HERO", Remote: "github.com/a/confirmed"})
	require.NoError(t, err)
	require.Empty(t, out.Repos)
}
