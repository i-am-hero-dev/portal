package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// A due warm-up waits while a run is going and runs once none is left;
// it runs once per upkeep, not on every loop turn.
func TestWarmIfDue_WaitsForRuns(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2}
	var warmed int
	l := &Loop{Cfg: cfg, Log: zap.NewNop(), Work: &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now},
		WarmGoCache: func(context.Context) []MirrorResult { warmed++; return nil }}
	ctx := context.Background()

	require.False(t, l.warmIfDue(ctx), "not due")
	l.Work.warmDue.Store(true)
	l.active = 1
	require.False(t, l.warmIfDue(ctx), "a run is going")
	require.Zero(t, warmed)

	l.active = 0
	require.True(t, l.warmIfDue(ctx))
	require.False(t, l.warmIfDue(ctx), "once per upkeep")
	require.Equal(t, 1, warmed)
}
