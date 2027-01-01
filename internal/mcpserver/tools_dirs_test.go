package mcpserver_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/errx"
)

func agentCtx() context.Context {
	return tokenhandlers.WithToken(context.Background(),
		&model.Token{Name: "MCP · Claude Code", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}})
}

// A token proposes a directory (pending, nothing linked); the owner's session adds it confirmed.
func TestAddDirectory_TokenIsPendingSessionIsConfirmed(t *testing.T) {
	s, repos, f := repoServer(t)
	repos.EXPECT().ProposeDirectory(mock.Anything, mock.Anything, "/Users/me/code/notes/", "MCP · Claude Code").RunAndReturn(
		func(_ context.Context, _, dir, by string) (*eventmodel.Route, error) {
			r := routeTo(t, dir)
			r.Status, r.ProposedBy = eventmodel.RouteStatusPending, by
			f.routes, f.proposedBy = append(f.routes, *r), by
			return r, nil
		}).Once()
	repos.EXPECT().AddDirectory(mock.Anything, mock.Anything, "/Users/me/docs").RunAndReturn(
		func(_ context.Context, _, dir string) (*eventmodel.Route, int, error) {
			r := routeTo(t, dir)
			f.routes = append(f.routes, *r)
			return r, 7, nil
		}).Once()
	_, out, err := mcpserver.AddDirectory(s, agentCtx(), nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/notes/"})
	require.NoError(t, err)
	require.Equal(t, "MCP · Claude Code", f.proposedBy)
	require.Len(t, out.Directories, 1)
	require.Equal(t, "/Users/me/code/notes", out.Directories[0].Path)
	require.Equal(t, "pending", out.Directories[0].Status)
	require.Equal(t, "MCP · Claude Code", out.Directories[0].ProposedBy)
	require.Zero(t, out.Linked)
	require.Empty(t, out.Repos)

	_, out, err = mcpserver.AddDirectory(s, context.Background(), nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/docs"})
	require.NoError(t, err)
	require.Len(t, out.Directories, 2)
	require.Equal(t, "confirmed", out.Directories[1].Status)
	require.Equal(t, 7, out.Linked)
}

func TestAddDirectory_RejectsRelativeAndShallowPaths(t *testing.T) {
	s, repos, f := repoServer(t)
	repos.EXPECT().ProposeDirectory(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _, dir, _ string) (*eventmodel.Route, error) {
			return eventmodel.NewRoute(eventmodel.RouteCwdPrefix, dir)
		}) // the service's own rule refuses the path
	for _, p := range []string{"code/notes", "/Users", ""} {
		_, _, err := mcpserver.AddDirectory(s, agentCtx(), nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: p})
		require.Equal(t, 422, errx.HTTPStatus(err), p)
	}
	require.Empty(t, f.routes)
}

func TestAddDirectory_RunTokenRefused(t *testing.T) {
	s, _, f := repoServer(t) // no call of the service is expected
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", Scopes: []string{model.ScopeTasksWrite}})
	_, _, err := mcpserver.AddDirectory(s, run, nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	_, _, err = mcpserver.RemoveDirectory(s, run, nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	require.Empty(t, f.routes)
}

func TestRemoveDirectory_TokenRemovesPending(t *testing.T) {
	s, repos, f := repoServer(t)
	pending := "/Users/me/code/x"
	repos.EXPECT().RemoveDirectory(mock.Anything, mock.Anything, "/Users/me/code/x/").Run(func(context.Context, string, string) {
		f.routes = slices.DeleteFunc(f.routes, func(r eventmodel.Route) bool { return r.Pattern == pending })
	}).Return(nil).Once()
	repos.EXPECT().RemoveDirectory(mock.Anything, mock.Anything, pending).Return(agentevent.ErrRouteNotFound).Once()
	f.routes = []eventmodel.Route{
		{Kind: eventmodel.RouteCwdPrefix, Pattern: "/Users/me/code/x", Status: eventmodel.RouteStatusPending},
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/b"},
	}
	_, out, err := mcpserver.RemoveDirectory(s, agentCtx(), nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x/"})
	require.NoError(t, err)
	require.Empty(t, out.Directories)
	require.Len(t, out.Repos, 1)
	_, _, err = mcpserver.RemoveDirectory(s, agentCtx(), nil, mcpserver.DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 404, errx.HTTPStatus(err))
}

// routeTo is the directory route the repo service would store.
func routeTo(t *testing.T, dir string) *eventmodel.Route {
	r, err := eventmodel.NewRoute(eventmodel.RouteCwdPrefix, dir)
	require.NoError(t, err)
	return r
}
