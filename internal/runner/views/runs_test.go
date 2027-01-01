package views

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestFlags_HideOnceThePRExists(t *testing.T) {
	d := RunsData{Runs: []*model.Run{
		{Deliveries: []model.Delivery{{Repo: "alice/portal", Branch: "hero/DEMO-1", NeedsPR: "needs PR — gh: not logged in"}}},
		{Deliveries: []model.Delivery{{Repo: "alice/old", Branch: "hero/DEMO-1", NeedsPR: "older run"}}},
	}}
	require.Len(t, d.Flags(), 1, "only the newest delivering run counts")
	d.PRs = []string{"alice/portal hero/DEMO-1"}
	require.Empty(t, d.Flags(), "a PR opened by hand clears the flag")
	d.PRs = []string{"alice/portal *"}
	require.Empty(t, d.Flags(), "a PR link added to the task clears it too")
	d.PRs = []string{"alice/other *"}
	require.Len(t, d.Flags(), 1, "a PR of another repo does not")

	d.Runs[0].Deliveries = []model.Delivery{{Repo: "a/b", PRURL: "javascript:alert(1)"}, {Repo: "a/b", PRURL: "https://github.com/a/b/pull/2", PRNumber: 2}}
	require.Len(t, d.PRLinks(), 1, "only https://github.com/ links are rendered")
}

func TestFlags_RepoCaseDoesNotMatter(t *testing.T) {
	d := RunsData{
		Runs: []*model.Run{{Deliveries: []model.Delivery{{Repo: "alice/portal", Branch: "hero/DEMO-1", NeedsPR: "x"}}}},
		PRs:  []string{"ALICE/Portal hero/DEMO-1"},
	}
	require.Empty(t, d.Flags())
}

func TestWorkspace_SaysWhenTheRepoIsTheProjectDefault(t *testing.T) {
	require.Equal(t, "scratch", workspace(&model.Run{}))
	require.Equal(t, "repo a/b", workspace(&model.Run{Repos: []string{"a/b"}}))
	require.Equal(t, "repo a/b (project default)", workspace(&model.Run{Repos: []string{"a/b"}, RepoFromDefault: true}))
	require.Equal(t, "repo a/b + skill demo", workspace(&model.Run{Repos: []string{"a/b"}, Skills: []string{"demo"}}))
}

func TestPushedBranches_UntilThePRExists(t *testing.T) {
	d := &RunsData{Runs: []*model.Run{
		{}, // a run that delivered nothing
		{Deliveries: []model.Delivery{{Repo: "acme/shop", Branch: "hero/DEMO-1", By: "gh:alice"}, {Repo: "acme/api", Branch: "hero/DEMO-1", NeedsPR: "branch not pushed"}}},
		{Deliveries: []model.Delivery{{Repo: "acme/old", Branch: "hero/DEMO-1"}}},
	}}
	got := d.PushedBranches()
	if len(got) != 1 || got[0].Repo != "acme/shop" {
		t.Fatalf("only what the newest delivering run pushed: %+v", got)
	}
	for _, pr := range []string{"Acme/Shop hero/DEMO-1", "acme/shop *"} {
		d.PRs = []string{pr}
		if got = d.PushedBranches(); len(got) != 0 {
			t.Fatalf("the pull request is shown instead: %+v", got)
		}
	}
	if flagLabel("needs PR — gh: not logged in") != "needs PR" || flagLabel("branch not pushed — App: no access") != "not delivered" || flagLabel(model.OthersNotDelivered) != "not delivered" {
		t.Fatal("the chip names what is missing")
	}
}
