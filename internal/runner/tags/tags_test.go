package tags_test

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

func TestIsAgentTaskAndRepos(t *testing.T) {
	tk := &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "computer"}, {Key: "repo", Value: "a/b"}, {Key: "repo", Value: "c/d"}}}
	require.False(t, tags.IsAgentTask(tk), "computer is not agent")
	require.Equal(t, []string{"a/b", "c/d"}, tags.Repos(tk))
	tk.Tags = append(tk.Tags, taskmodel.TagPair{Key: "agent"})
	require.True(t, tags.IsAgentTask(tk))
	require.False(t, tags.IsAgentTask(&taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "agents"}}}), "a prefix is not the context")
}

// routes is a fake agentevent.Routes: only ListRoutes is used.
type routes struct {
	agentevent.Routes
	list []agentmodel.Route
}

func (r routes) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return &agentevent.RouteList{Routes: r.list}, nil
}

func TestRepoChecker(t *testing.T) {
	ctx := context.Background()
	tk := &taskmodel.Task{ProjectID: bson.NewObjectID()}
	c := tags.RepoChecker{Routes: routes{list: []agentmodel.Route{
		{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"},
		{Kind: agentmodel.RouteCwdPrefix, Pattern: "/Users/me/code/x"},
	}}}
	require.NoError(t, c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo", Value: "tggo/iamhero.dev"}))
	require.NoError(t, c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo", Value: "TGGO/iamhero.dev"}), "case does not matter")
	require.NoError(t, c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "home"}), "other tags pass")

	err := c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo", Value: "evil/repo"})
	require.Error(t, err)
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.Contains(t, err.Error(), "its repos: tggo/iamhero.dev")
	require.Error(t, c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo", Value: "me/code/x"}), "a directory rule is not a repo")
	require.Error(t, c.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo"}), "empty value")

	err = tags.RepoChecker{Routes: routes{}}.CheckTag(ctx, tk, taskmodel.TagPair{Key: "repo", Value: "a/b"})
	require.Contains(t, err.Error(), "has no repos yet")
}

func TestRepos_LowercasesValues(t *testing.T) {
	tk := &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "repo", Value: "TGGO/IamHero.dev"}}}
	require.Equal(t, []string{"tggo/iamhero.dev"}, tags.Repos(tk))
}

func TestProjectRepos(t *testing.T) {
	got, err := tags.ProjectRepos(context.Background(), routes{list: []agentmodel.Route{
		{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"},
		{Kind: agentmodel.RouteCwdPrefix, Pattern: "/x"},
	}}, "p")
	require.NoError(t, err)
	require.Equal(t, []string{"tggo/iamhero.dev"}, got)
}
