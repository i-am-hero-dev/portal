//go:build night

package runnercli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A check run reuses the task's run folder, which still holds the branch an
// earlier run left; the reviewer must see the default branch as it is now.
func TestCheckoutDefault_ReusedCloneShowsTodaysMain(t *testing.T) {
	t.Parallel()
	checkout, _ := pushedBranch(t)
	ws := newWorkspace(t, checkout)
	f, err := ws.PrepareClones(context.Background(), "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	old := run(t, f.Repos[0], "rev-parse", "HEAD")

	// The fix lands on main after the earlier run.
	commitOn(t, checkout, "main", "fix.txt")
	run(t, checkout, "push", "-q", "origin", "main")
	run(t, checkout, "fetch", "-q", "origin")

	require.NoError(t, ws.checkoutDefaultAll(context.Background(), f))
	head := run(t, f.Repos[0], "rev-parse", "HEAD")
	require.NotEqual(t, old, head)
	require.Equal(t, run(t, checkout, "rev-parse", "main"), head, "the clone is on today's main")
	require.Equal(t, "hero/HERO-1", run(t, f.Repos[0], "branch", "--show-current"))
}
