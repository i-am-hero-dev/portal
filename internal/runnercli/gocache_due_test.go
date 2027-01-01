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
	warmed := make(chan struct{}, 2)
	l := &Loop{Cfg: cfg, Log: zap.NewNop(), Work: &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now},
		WarmGoCache: func(context.Context) []MirrorResult { warmed <- struct{}{}; return nil }}
	ctx := context.Background()

	require.False(t, l.warmIfDue(ctx), "not due")
	l.Work.warmDue.Store(true)
	l.active = 1
	require.False(t, l.warmIfDue(ctx), "a run is going")
	require.Empty(t, warmed)

	l.active = 0
	require.True(t, l.warmIfDue(ctx))
	<-warmed
	require.Eventually(t, func() bool { return !l.warming() }, time.Second, time.Millisecond)
	require.False(t, l.warmIfDue(ctx), "once per upkeep")
}
