package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
)

// Without them the service would answer that nobody has seen a task and nobody is free.
func TestConfig_NeedsEvents(t *testing.T) {
	c := &Config{
		Store: struct{ orchestrator.Store }{}, Facts: struct{ orchestrator.RunFacts }{}, Events: struct{ orchestrator.Events }{},
		Tasks: struct{ Tasks }{}, Sessions: struct{ Sessions }{}, Logger: zap.NewNop(),
	}
	require.NoError(t, c.Validate())
	c.Events = nil
	require.ErrorContains(t, c.Validate(), "events")
}
