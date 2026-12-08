package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// fakeRoutes lists a fixed set of project rules.
type fakeRoutes struct{ list []agentmodel.Route }

func (f fakeRoutes) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return &agentevent.RouteList{Routes: f.list}, nil
}

func TestRuns_checkRepos(t *testing.T) {
	task := &taskmodel.Task{ProjectID: bson.NewObjectID()}
	rule := agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"}
	tests := []struct {
		name    string
		routes  fakeRoutes
		noCheck bool
		repos   []string
		wantErr bool
	}{
		{name: "repo still in the project", routes: fakeRoutes{[]agentmodel.Route{rule}}, repos: []string{"tggo/iamhero.dev"}},
		{name: "case does not matter", routes: fakeRoutes{[]agentmodel.Route{rule}}, repos: []string{"TGGO/IamHero.dev"}},
		{name: "repo removed from the project", routes: fakeRoutes{}, repos: []string{"tggo/iamhero.dev"}, wantErr: true},
		{name: "one of two repos removed", routes: fakeRoutes{[]agentmodel.Route{rule}}, repos: []string{"tggo/iamhero.dev", "a/b"}, wantErr: true},
		{name: "no repo tags: scratch run passes", routes: fakeRoutes{}, repos: nil},
		{name: "check not wired: skipped", noCheck: true, repos: []string{"a/b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Runs{}
			if !tt.noCheck {
				s.SetRepoRoutes(tt.routes)
			}
			err := s.checkRepos(context.Background(), task, tt.repos)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.True(t, isRefusal(err), "a removed repo is a refusal, so a queued run is failed with the reason")
			require.Equal(t, 422, errx.HTTPStatus(err))
		})
	}
}

// HERO-271: a repo an agent proposed and the owner has not confirmed is
// refused before any clone, with the message naming the wait.
func TestRuns_checkRepos_PendingRepoWaitsForOwner(t *testing.T) {
	task := &taskmodel.Task{ProjectID: bson.NewObjectID()}
	pending := agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/a/b", Status: agentmodel.RouteStatusPending}
	s := &Runs{}
	s.SetRepoRoutes(fakeRoutes{[]agentmodel.Route{pending}})

	err := s.checkRepos(context.Background(), task, []string{"a/b"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "repo a/b waits for the owner's confirmation")
	require.True(t, isRefusal(err))

	err = s.checkDefaultRepo(context.Background(), task, "a/b")
	require.Error(t, err)
	require.Contains(t, err.Error(), "waits for the owner's confirmation")

	// the same repo once confirmed (no status) runs
	s.SetRepoRoutes(fakeRoutes{[]agentmodel.Route{{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/a/b"}}})
	require.NoError(t, s.checkRepos(context.Background(), task, []string{"a/b"}))
}

func TestProjectRepos_SkipsPending(t *testing.T) {
	routes := fakeRoutes{[]agentmodel.Route{
		{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/a/ok"},
		{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/a/new", Status: agentmodel.RouteStatusPending},
	}}
	names, err := tags.ProjectRepos(context.Background(), routes, "p")
	require.NoError(t, err)
	require.Equal(t, []string{"a/ok"}, names, "default repo choices and tag checks list confirmed repos only")
}
