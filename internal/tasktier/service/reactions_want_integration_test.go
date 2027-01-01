//go:build integration

package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

const wantFile = `tiers:
  - name: infra
    reactions:
      - review: check
        holds: merge
      - review: security
  - name: ui
    reactions:
      - review: check
        holds: close
  - name: docs
`

// What a task's tiers ask for: one review per kind with the strictest hold,
// and "not yet" while the diff or the tier file is still read.
func TestReactions_OfTheEffectiveTiers(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", wantFile
	actual := func(state string, names ...string) *model.Task {
		return &model.Task{ProjectID: e.pid, Tier: &tasktier.Values{Actual: tasktier.Actual{State: state, Names: names}}}
	}

	_, _, err := e.svc.Reactions(e.ctx, actual(tasktier.StateComplete, "infra"))
	require.ErrorIs(t, err, reaction.ErrTierPending, "the file was never read")
	e.refresh()

	rs, gates, err := e.svc.Reactions(e.ctx, actual(tasktier.StateComplete, "infra", "ui"))
	require.NoError(t, err)
	assert.False(t, gates)
	assert.ElementsMatch(t, []tasktier.Reaction{
		{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth}, {Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsNone},
	}, rs)

	rs, _, err = e.svc.Reactions(e.ctx, actual(tasktier.StateComplete, "docs"))
	require.NoError(t, err)
	assert.Empty(t, rs)

	_, _, err = e.svc.Reactions(e.ctx, actual(tasktier.StatePending))
	require.ErrorIs(t, err, reaction.ErrTierPending, "the diff is being read")

	*e.def = ""
	rs, _, err = e.svc.Reactions(e.ctx, actual(tasktier.StateComplete, "infra"))
	require.NoError(t, err)
	assert.Empty(t, rs, "a project without a repo has nothing to review")
}
