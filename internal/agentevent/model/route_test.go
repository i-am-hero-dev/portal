package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

func TestNormalizeRemote_SameRepoSameKey(t *testing.T) {
	want := "github.com/tggo/iamhero.dev"
	for _, in := range []string{
		"git@github.com:tggo/iamhero.dev.git",
		"https://github.com/tggo/iamhero.dev.git",
		"https://user:pw@GitHub.com/tggo/iamhero.dev/",
		"ssh://git@github.com/tggo/iamhero.dev",
		" github.com/tggo/iamhero.dev ",
	} {
		assert.Equal(t, want, model.NormalizeRemote(in), in)
	}
}

func TestNewRoute_Validation(t *testing.T) {
	cases := []struct {
		name, kind, pattern string
		ok                  bool
	}{
		{"remote ok", model.RouteGitRemote, "git@github.com:a/b.git", true},
		{"remote without path", model.RouteGitRemote, "github.com", false},
		{"cwd ok", model.RouteCwdPrefix, "/Users/me/code/", true},
		{"cwd relative", model.RouteCwdPrefix, "code/app", false},
		{"cwd too broad", model.RouteCwdPrefix, "/Users", false},
		{"cwd root", model.RouteCwdPrefix, "/", false},
		{"unknown kind", "regex", "x", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := model.NewRoute(c.kind, c.pattern)
			if !c.ok {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.NotContains(t, r.Pattern[1:], "//")
		})
	}
}

func TestMatchRoute_Precedence(t *testing.T) {
	routes := []model.Route{
		{ProjectKey: "WIDE", Kind: model.RouteCwdPrefix, Pattern: "/Users/me/code"},
		{ProjectKey: "NARROW", Kind: model.RouteCwdPrefix, Pattern: "/Users/me/code/app"},
		{ProjectKey: "REPO", Kind: model.RouteGitRemote, Pattern: "github.com/a/b"},
	}
	pick := func(cwd, remote string) string {
		if r := model.MatchRoute(routes, cwd, remote); r != nil {
			return r.ProjectKey
		}
		return ""
	}
	assert.Equal(t, "NARROW", pick("/Users/me/code/app/cmd", ""), "longest prefix")
	assert.Equal(t, "WIDE", pick("/Users/me/code/other", ""))
	assert.Equal(t, "REPO", pick("/Users/me/code/app", "git@github.com:a/b.git"), "remote beats directory")
	assert.Equal(t, "", pick("/Users/me/codex", ""), "prefix stops at a path boundary")
	assert.Equal(t, "", pick("", ""))
}

// HERO-271: a pending repo routes nothing; a route without status (every
// route stored before HERO-271) is confirmed.
func TestMatchRoute_IgnoresPending(t *testing.T) {
	pending := model.Route{Kind: model.RouteGitRemote, Pattern: "github.com/a/b", Status: model.RouteStatusPending}
	require.Nil(t, model.MatchRoute([]model.Route{pending}, "/w", "git@github.com:a/b.git"))

	old := model.Route{Kind: model.RouteGitRemote, Pattern: "github.com/a/b"}
	require.False(t, old.IsPending())
	require.Equal(t, "confirmed", old.StatusLabel())
	require.NotNil(t, model.MatchRoute([]model.Route{pending, old}, "/w", "git@github.com:a/b.git"))
}
