//go:build night

package runnercli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"iamhero.dev/pkg/utc"
)

// The sweep keeps commits that did not leave the machine, and the task says
// why: the agent did not finish, or the push was refused.
func TestHostedCopy_UndeliveredStaysAndSaysWhy(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		finished bool
		why      string
	}{
		"did not finish": {false, "the session did not finish, commits that wait: 1"},
		"push refused":   {true, "needs PR"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			e.refuse = true
			r, folder := e.starts("DEMO-1")
			id := e.session(r, folder)
			sha := e.commit(folder, "work.txt")
			e.ends(r, id, tc.finished)
			require.Len(t, e.deliveries, 1)
			require.Contains(t, e.deliveries[0].NeedsPR, tc.why)
			require.Zero(t, e.handovers, "not to review")

			ws := e.loop.workspace()
			ws.Now = func() time.Time { return utc.Now().Add(60 * 24 * time.Hour) }
			res := ws.Sweep(t.Context(), map[string]string{"DEMO-1": "done"}, nil, nil)
			require.Len(t, res, 1)
			require.False(t, res[0].Removed)
			require.Contains(t, res[0].Reason, tc.why)
			require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
			ws.Now = utc.Now

			// The next session has them, and delivers them when it finishes.
			e.refuse = false
			r, folder = e.starts("DEMO-1")
			require.Equal(t, sha, run(t, folder, "rev-parse", "HEAD"))
			e.ends(r, e.session(r, folder), true)
			require.Equal(t, sha, e.onGitHub("hero/DEMO-1"))
			require.Equal(t, 1, e.handovers)
			require.NoDirExists(t, folder)
		})
	}
}
