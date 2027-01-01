package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSweep_NoHubAnswerKeepsEverything(t *testing.T) {
	t.Parallel()
	ws := newWorkspace(t, gitRepo(t))
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.NoError(t, ws.Release(f))
	ws.Now = func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	res := ws.Sweep(context.Background(), nil, nil, nil)
	require.Len(t, res, 1)
	require.False(t, res[0].Removed, "without task states every task counts as open")
}

// A run that took the folder after the sweep looked keeps it.
func TestSweep_ReserveLosesToALiveRun(t *testing.T) {
	t.Parallel()
	ws := newWorkspace(t, gitRepo(t))
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	ok, err := ws.Reg.Reserve(f.Main())
	require.NoError(t, err)
	require.False(t, ok, "live: not reserved")
	require.NoError(t, ws.Release(f))
	ok, err = ws.Reg.Reserve(f.Main())
	require.NoError(t, err)
	require.True(t, ok)
	_, err = ws.Prepare(context.Background(), "r2", "HERO-1", []string{"alice/portal"})
	require.ErrorContains(t, err, "in use", "a reserved folder is not handed to a run")
}
