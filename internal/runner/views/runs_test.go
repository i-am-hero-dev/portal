package views

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestFlags_HideOnceThePRExists(t *testing.T) {
	d := RunsData{Runs: []*model.Run{
		{Deliveries: []model.Delivery{{Repo: "tggo/iamhero.dev", Branch: "hero/HERO-1", NeedsPR: "needs PR — gh: not logged in"}}},
		{Deliveries: []model.Delivery{{Repo: "tggo/old", Branch: "hero/HERO-1", NeedsPR: "older run"}}},
	}}
	require.Len(t, d.Flags(), 1, "only the newest delivering run counts")
	d.PRs = []string{"tggo/iamhero.dev hero/HERO-1"}
	require.Empty(t, d.Flags(), "a PR opened by hand clears the flag")
	d.PRs = []string{"tggo/iamhero.dev *"}
	require.Empty(t, d.Flags(), "a PR link added to the task clears it too")
	d.PRs = []string{"tggo/other *"}
	require.Len(t, d.Flags(), 1, "a PR of another repo does not")

	d.Runs[0].Deliveries = []model.Delivery{{Repo: "a/b", PRURL: "javascript:alert(1)"}, {Repo: "a/b", PRURL: "https://github.com/a/b/pull/2", PRNumber: 2}}
	require.Len(t, d.PRLinks(), 1, "only https://github.com/ links are rendered")
}

func TestFlags_RepoCaseDoesNotMatter(t *testing.T) {
	d := RunsData{
		Runs: []*model.Run{{Deliveries: []model.Delivery{{Repo: "tggo/iamhero.dev", Branch: "hero/HERO-1", NeedsPR: "x"}}}},
		PRs:  []string{"TGGO/IamHero.dev hero/HERO-1"},
	}
	require.Empty(t, d.Flags())
}

func TestWorkspace_SaysWhenTheRepoIsTheProjectDefault(t *testing.T) {
	require.Equal(t, "scratch", workspace(&model.Run{}))
	require.Equal(t, "repo a/b", workspace(&model.Run{Repos: []string{"a/b"}}))
	require.Equal(t, "repo a/b (project default)", workspace(&model.Run{Repos: []string{"a/b"}, RepoFromDefault: true}))
	require.Equal(t, "repo a/b + skill humanizer", workspace(&model.Run{Repos: []string{"a/b"}, Skills: []string{"humanizer"}}))
}
