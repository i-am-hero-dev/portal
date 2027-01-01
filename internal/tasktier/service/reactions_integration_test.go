//go:build integration

package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

const reactionFile = "tiers:\n  - name: infra\n    reactions:\n      - review: codex\n        holds: merge\n      - review: check\n"

// Reactions are stored and read back the same at every level: the user's set,
// the project's set and the repo file, there also from the stored read.
func TestActive_ReactionsAtEveryLevel(t *testing.T) {
	e := newEnv(t)
	want, issues := tasktier.ParseYAML([]byte(reactionFile))
	require.Empty(t, issues)
	require.Len(t, want[0].Reactions, 2)
	check := func(source tasktier.Source) {
		t.Helper()
		a, err := e.svc.Active(e.ctx, e.pid)
		require.NoError(t, err)
		assert.Equal(t, source, a.Source)
		assert.Equal(t, want[0].Reactions, a.Set[0].Reactions)
		assert.Equal(t, want.Version(), a.Version)
	}

	issues, err := e.svc.SaveUser(e.ctx, reactionFile)
	require.NoError(t, err)
	require.Empty(t, issues)
	check(tasktier.SourceUser)

	require.NoError(t, e.svc.CopyUserToProject(e.ctx, e.pid))
	check(tasktier.SourceProject)

	*e.def, e.repo.content = "acme/app", reactionFile
	e.refresh()
	check(tasktier.SourceRepo)
	check(tasktier.SourceRepo)
	assert.Equal(t, 1, e.repo.reads, "the second answer is the stored one")

	issues, err = e.svc.SaveUser(e.ctx, "tiers:\n  - name: infra\n    reactions:\n      - review: deploy\n")
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, 4, issues[0].Line)
}
