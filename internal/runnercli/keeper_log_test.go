package runnercli

import (
	"context"
	"errors"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"testing"
)

func TestKeeperCleanupWarning(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	defer zap.ReplaceGlobals(zap.New(core))()
	cleanupKeeperJob(t.Context(), "fixture", transport.StartedKeeper{Stop: func(context.Context) error { return errors.New("stop refused") }})
	require.Equal(t, 1, logs.Len())
	entry := logs.All()[0]
	require.Equal(t, "fixture", entry.ContextMap()["job"])
	require.Equal(t, "stop refused", entry.ContextMap()["error"])
}
