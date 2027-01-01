//go:build night

package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"iamhero.dev/internal/prpolicy"
)

// A path of the list goes out as a pull request that says who merges it.
func TestDeliver_WhatTheOwnerMergesIsPushed(t *testing.T) {
	ws, f, bare := deliverSetup(t)
	calls := fakeGH(t, true)
	reg, err := ws.Reg.Find(f.Repos[0])
	require.NoError(t, err)
	e := &copyEnv{t: t}
	e.writes(f.Main(), ".githooks/pre-push", "x")
	hub := &deliverHub{token: "app-token"}
	stuck, errs := ws.deliver(t.Context(), hub.mock(t), "r1", "", f, DeliverPR)
	require.Empty(t, errs)
	require.Zero(t, stuck)
	require.Empty(t, hub.delivered[0].NeedsPR)
	require.Equal(t, run(t, reg.Checkout, "rev-parse", "refs/heads/"+reg.Branch), run(t, bare, "rev-parse", "refs/heads/hero/HERO-1"))
	require.Contains(t, strings.Join(*calls, "\n"), "It needs the permission of the owner, after its review: it changes `.githooks/pre-push`")
}

// The repo's own list counts as the default branch has it. What is on it is pushed,
// and the branch cannot take a path off.
func TestGuardedChanges_TheListOfTheDefaultBranch(t *testing.T) {
	t.Parallel()
	const list = "owner_merges: [infra/, scripts/deploy*]"
	for name, tt := range map[string]struct {
		main  string // the file on the default branch
		ours  map[string]string
		want  guarded
		note  string
		noted bool // the policy cannot be used
	}{
		"no list":                  {ours: map[string]string{"infra/a.yml": "x"}},
		"on the list":              {main: list, ours: map[string]string{"infra/a.yml": "x", "a.go": "x"}, want: guarded{held: []string{"infra/a.yml"}}, note: "it changes `infra/a.yml`"},
		"blocked and on the list":  {main: list, ours: map[string]string{"scripts/deploy.sh": "x", ".github/w.yml": "x"}, want: guarded{blocked: []string{".github/w.yml"}, held: []string{"scripts/deploy.sh"}}},
		"only the branch has one":  {ours: map[string]string{prpolicy.Path: list, "infra/a.yml": "x"}, want: guarded{blocked: []string{prpolicy.Path}}},
		"the branch empties it":    {main: list, ours: map[string]string{prpolicy.Path: "required: false", "infra/a.yml": "x"}, want: guarded{blocked: []string{prpolicy.Path}, held: []string{"infra/a.yml"}}},
		"a list that has no sense": {main: "nonsense: 1", ours: map[string]string{"a.go": "x"}, noted: true, note: "cannot be used"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, e := gitRepo(t), &copyEnv{t: t}
			if tt.main != "" {
				e.writes(dir, prpolicy.Path, tt.main)
			}
			run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1")
			for file, text := range tt.ours {
				e.writes(dir, file, text)
			}
			hits, err := guardedChanges(t.Context(), dir, "refs/heads/main", "hero/DEMO-1")
			require.NoError(t, err)
			require.ElementsMatch(t, tt.want.blocked, hits.blocked)
			require.ElementsMatch(t, tt.want.held, hits.held)
			require.Equal(t, tt.noted, hits.policy != nil)
			require.Contains(t, hits.note(), tt.note)
		})
	}
}
