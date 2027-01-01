package mcpserver_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// run tokens never call the repo tools; every other token and the session pass this wall.
func TestRefuseRunToken(t *testing.T) {
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1"})
	err := mcpserver.RefuseRunToken(run, "add_repo")
	require.Error(t, err)
	require.Equal(t, 403, errx.HTTPStatus(err))
	for name, tok := range map[string]*model.Token{
		"agent token":     {Name: "claude", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}},
		"assistant token": {Name: "assistant", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}},
		"user token":      {Name: "laptop", ActorType: "user", Scopes: []string{model.ScopeTasksWrite}},
	} {
		require.NoError(t, mcpserver.RefuseRunToken(tokenhandlers.WithToken(context.Background(), tok), "add_repo"), name)
	}
	require.NoError(t, mcpserver.RefuseRunToken(context.Background(), "add_repo"), "session")
}

// repoList is what the repo service stores; proposedBy is who proposed the last pending repo.
type repoList struct {
	routes     []eventmodel.Route
	proposedBy string
}

// repoServer is a server of the project HERO over the two calls a test expects.
func repoServer(t *testing.T) (*mcpserver.Server, *mocks.ProjectRepos, *repoList) {
	f, repos := &repoList{}, mocks.NewProjectRepos(t)
	repos.EXPECT().ListRoutes(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) (*agentevent.RouteList, error) {
		return &agentevent.RouteList{Routes: f.routes}, nil
	}).Maybe()
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	return mcpserver.Bare(&mcpserver.Config{Projects: mcpserver.Listing(t, proj), Repos: repos}), repos, f
}

// A token adds a repo as pending (and nothing is linked); the owner's session adds it confirmed.
func TestAddRepo_TokenIsPendingSessionIsConfirmed(t *testing.T) {
	s, repos, f := repoServer(t)
	repos.EXPECT().ProposeRepo(mock.Anything, mock.Anything, "git@github.com:a/b.git", "app", "MCP · Claude Code").RunAndReturn(
		func(_ context.Context, _, remote, label, by string) (*eventmodel.Route, error) {
			r := eventmodel.Route{Kind: eventmodel.RouteGitRemote, Pattern: eventmodel.NormalizeRemote(remote), Label: label, Status: eventmodel.RouteStatusPending, ProposedBy: by}
			f.routes, f.proposedBy = append(f.routes, r), by
			return &r, nil
		}).Once()
	repos.EXPECT().AddRepo(mock.Anything, mock.Anything, "github.com/c/d", "").RunAndReturn(
		func(_ context.Context, _, remote, label string) (*eventmodel.Route, int, error) {
			r := eventmodel.Route{Kind: eventmodel.RouteGitRemote, Pattern: eventmodel.NormalizeRemote(remote), Label: label}
			f.routes = append(f.routes, r)
			return &r, 4, nil
		}).Once()
	tok := &model.Token{Name: "MCP · Claude Code", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}}
	_, out, err := mcpserver.AddRepo(s, tokenhandlers.WithToken(context.Background(), tok), nil, mcpserver.AddRepoIn{ProjectKey: "HERO", Remote: "git@github.com:a/b.git", Label: "app"})
	require.NoError(t, err)
	require.Equal(t, "MCP · Claude Code", f.proposedBy)
	require.Len(t, out.Repos, 1)
	require.Equal(t, "pending", out.Repos[0].Status)
	require.Equal(t, "MCP · Claude Code", out.Repos[0].ProposedBy)
	require.Zero(t, out.Linked)

	_, out, err = mcpserver.AddRepo(s, context.Background(), nil, mcpserver.AddRepoIn{ProjectKey: "HERO", Remote: "github.com/c/d"})
	require.NoError(t, err)
	require.Len(t, out.Repos, 2)
	require.Equal(t, "confirmed", out.Repos[1].Status)
	require.Equal(t, 4, out.Linked)
}

func TestAddRepo_RunTokenRefused(t *testing.T) {
	s, _, f := repoServer(t) // neither add is expected
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", Scopes: []string{model.ScopeTasksWrite}})
	_, _, err := mcpserver.AddRepo(s, run, nil, mcpserver.AddRepoIn{ProjectKey: "HERO", Remote: "github.com/a/b"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	require.Empty(t, f.routes)
}

// remove_repo is open to tokens again, for a pending and a confirmed repo.
func TestRemoveRepo_TokenRemovesPendingAndConfirmed(t *testing.T) {
	s, repos, f := repoServer(t)
	for _, remote := range []string{"https://github.com/a/pending", "github.com/a/confirmed"} {
		repos.EXPECT().RemoveRepo(mock.Anything, mock.Anything, remote).Run(func(_ context.Context, _, remote string) {
			f.routes = slices.DeleteFunc(f.routes, func(r eventmodel.Route) bool { return r.Pattern == eventmodel.NormalizeRemote(remote) })
		}).Return(nil).Once()
	}
	f.routes = []eventmodel.Route{
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/pending", Status: eventmodel.RouteStatusPending},
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/confirmed"},
	}
	ctx := tokenhandlers.WithToken(context.Background(), &model.Token{Name: "claude", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}})
	_, out, err := mcpserver.RemoveRepo(s, ctx, nil, mcpserver.RemoveRepoIn{ProjectKey: "HERO", Remote: "https://github.com/a/pending"})
	require.NoError(t, err)
	require.Len(t, out.Repos, 1)
	_, out, err = mcpserver.RemoveRepo(s, ctx, nil, mcpserver.RemoveRepoIn{ProjectKey: "HERO", Remote: "github.com/a/confirmed"})
	require.NoError(t, err)
	require.Empty(t, out.Repos)
}
