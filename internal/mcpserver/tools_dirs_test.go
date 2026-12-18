package mcpserver

import (
	"context"
	"path"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// The directory methods of fakeRepos validate through eventmodel.NewRoute,
// so a bad path fails here the same way it fails in the real service.
func (f *fakeRepos) AddDirectory(_ context.Context, _, dir string) (*eventmodel.Route, int, error) {
	r, err := eventmodel.NewRoute(eventmodel.RouteCwdPrefix, dir)
	if err != nil {
		return nil, 0, err
	}
	f.routes = append(f.routes, *r)
	return r, 7, nil
}

func (f *fakeRepos) ProposeDirectory(_ context.Context, _, dir, by string) (*eventmodel.Route, error) {
	r, err := eventmodel.NewRoute(eventmodel.RouteCwdPrefix, dir)
	if err != nil {
		return nil, err
	}
	r.Status, r.ProposedBy = eventmodel.RouteStatusPending, by
	f.routes = append(f.routes, *r)
	f.proposed = by
	return r, nil
}

func (f *fakeRepos) RemoveDirectory(_ context.Context, _, dir string) error {
	want := path.Clean(dir)
	for i := range f.routes {
		if f.routes[i].Kind == eventmodel.RouteCwdPrefix && f.routes[i].Pattern == want {
			f.routes = append(f.routes[:i], f.routes[i+1:]...)
			return nil
		}
	}
	return agentevent.ErrRouteNotFound
}

func agentCtx() context.Context {
	return tokenhandlers.WithToken(context.Background(),
		&model.Token{Name: "MCP · Claude Code", ActorType: "agent", Scopes: []string{model.ScopeTasksWrite}})
}

// A token proposes a directory (pending, nothing linked); the owner's session adds it confirmed.
func TestAddDirectory_TokenIsPendingSessionIsConfirmed(t *testing.T) {
	s, repos := newRepoServer()
	_, out, err := s.addDirectory(agentCtx(), nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/notes/"})
	require.NoError(t, err)
	require.Equal(t, "MCP · Claude Code", repos.proposed)
	require.Len(t, out.Directories, 1)
	require.Equal(t, "/Users/me/code/notes", out.Directories[0].Path)
	require.Equal(t, "pending", out.Directories[0].Status)
	require.Equal(t, "MCP · Claude Code", out.Directories[0].ProposedBy)
	require.Zero(t, out.Linked)
	require.Empty(t, out.Repos)

	_, out, err = s.addDirectory(context.Background(), nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/docs"})
	require.NoError(t, err)
	require.Len(t, out.Directories, 2)
	require.Equal(t, "confirmed", out.Directories[1].Status)
	require.Equal(t, 7, out.Linked)
}

func TestAddDirectory_RejectsRelativeAndShallowPaths(t *testing.T) {
	s, repos := newRepoServer()
	for _, p := range []string{"code/notes", "/Users", ""} {
		_, _, err := s.addDirectory(agentCtx(), nil, DirectoryIn{ProjectKey: "HERO", Path: p})
		require.Equal(t, 422, errx.HTTPStatus(err), p)
	}
	require.Empty(t, repos.routes)
}

func TestAddDirectory_RunTokenRefused(t *testing.T) {
	s, repos := newRepoServer()
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", Scopes: []string{model.ScopeTasksWrite}})
	_, _, err := s.addDirectory(run, nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	_, _, err = s.removeDirectory(run, nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 403, errx.HTTPStatus(err))
	require.Empty(t, repos.routes)
}

func TestRemoveDirectory_TokenRemovesPending(t *testing.T) {
	s, repos := newRepoServer()
	repos.routes = []eventmodel.Route{
		{Kind: eventmodel.RouteCwdPrefix, Pattern: "/Users/me/code/x", Status: eventmodel.RouteStatusPending},
		{Kind: eventmodel.RouteGitRemote, Pattern: "github.com/a/b"},
	}
	_, out, err := s.removeDirectory(agentCtx(), nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x/"})
	require.NoError(t, err)
	require.Empty(t, out.Directories)
	require.Len(t, out.Repos, 1)
	_, _, err = s.removeDirectory(agentCtx(), nil, DirectoryIn{ProjectKey: "HERO", Path: "/Users/me/code/x"})
	require.Equal(t, 404, errx.HTTPStatus(err))
}
