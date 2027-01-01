package runnercli

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestRecipe_NoRecipeOnTheDefaultBranchMeansNoHooks(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	rc, err := snapshotRecipe(t.Context(), checkout, t.TempDir())
	require.NoError(t, err)
	require.Nil(t, rc)
}

// Two runs that one hub made in the same second: their ids differ only at the
// end. The services of one are not those of the other.
func TestRecipe_TwoRunsOfTheSameSecond(t *testing.T) {
	t.Parallel()
	services := t.TempDir()
	service := services + "/$IAMHERO_RUN-mongo"
	rcs := []*Recipe{{
		Repo: "alice/portal", Dir: t.TempDir(),
		Setup:    &Hook{Run: `mkdir "` + service + `"`},
		Teardown: &Hook{Run: `rmdir "` + service + `"`},
	}}
	first := &proto.Run{ID: "6b15b5ac120000000000af01", TaskKey: "DEMO-1", Mode: model.ModeTest}
	second := &proto.Run{ID: "6b15b5ac120000000000af02", TaskKey: "DEMO-2", Mode: model.ModeTest}
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t), "true")
	for _, r := range []*proto.Run{first, second} {
		require.NoError(t, l.setUp(t.Context(), rcs, r, func() {}, nil, nil))
	}
	require.NoError(t, tearDown(t.Context(), t.TempDir(), rcs, first, nil))
	left, err := os.ReadDir(services)
	require.NoError(t, err)
	require.Len(t, left, 1)
	require.Equal(t, agentName(second.ID)+"-mongo", left[0].Name())
}
