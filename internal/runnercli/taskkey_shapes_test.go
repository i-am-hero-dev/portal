package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Prepare takes every task key the hub can make: a 1-letter project, a
// 10-letter one, and one with a collision suffix (12 characters).
func TestPrepare_AcceptsEveryGeneratedKeyShape(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir()}
	ws := &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
	for i, key := range []string{"A-1", "HERO-12", "ABCDEFGHIJ-7", "ABCDEFGHIJ12-5"} {
		_, err := ws.Prepare(context.Background(), "r"+string(rune('a'+i)), key, nil)
		require.NoError(t, err, key)
	}
	_, err := ws.Prepare(context.Background(), "rz", "hero-1", nil)
	require.ErrorContains(t, err, "bad task key")
}
