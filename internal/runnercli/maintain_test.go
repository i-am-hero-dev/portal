//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A clone of an auto run owns its objects, so gc of the mirror cannot break
// it; a clone that still borrows (made before HERO-221) holds the gc back.
func TestMaintainMirrors_GcSafeForClonesSkipsBorrowedMirrors(t *testing.T) {
	t.Parallel()
	_, url := fakeGitHub(t)
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2, github: url}
	ws := &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
	ctx := context.Background()

	f, err := ws.PrepareClones(ctx, "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	alt := filepath.Join(f.Main(), ".git", "objects", "info", "alternates")
	require.NoFileExists(t, alt, "the clone has its own objects")

	res := ws.MaintainMirrors(ctx)
	require.Len(t, res, 1)
	require.True(t, res[0].Done, res[0].Reason)
	run(t, f.Main(), "fsck", "--no-progress") // the clone is whole after the gc

	require.NoError(t, os.WriteFile(alt, []byte(ws.mirrorDir("alice/portal")+"/objects\n"), 0o600))
	res = ws.MaintainMirrors(ctx)
	require.False(t, res[0].Done)
	require.Contains(t, res[0].Reason, "still borrows")
}
