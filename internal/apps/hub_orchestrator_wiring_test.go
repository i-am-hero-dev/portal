package apps

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/apps/config"
	projstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
)

// The hub wires the orchestrator service with what it asks, and no Temporal
// client: it answers, and starts no run by itself.
func TestHubOrchestrator_WiresTheServiceWithoutStartingRuns(t *testing.T) {
	ses, _ := noDatabase(t)
	log := zap.NewNop()
	sessions := newSessionDeps(eventstore.NewMongoStorage(ses), projstore.NewMongoStorage(ses, log), ses, "", nil, "", log)
	svc, err := newOrchestrator(t.Context(), ses, nil, hubNudges{}, nil, &config.Config{}, log)(&routeDeps{agentSessions: sessions, taskSvc: struct{ task.Service }{}})
	require.NoError(t, err)
	require.NotNil(t, svc)
	_, err = svc.Wake(t.Context(), bson.NewObjectID(), nil)
	require.ErrorContains(t, err, "does not start such runs")
}
