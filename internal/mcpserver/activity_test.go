package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/stretchr/testify/mock"
	agentmocks "iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
)

// liveness answers every read with these rows.
func liveness(t *testing.T, m model.LivenessMap, err error) *agentmocks.LivenessReader {
	r := agentmocks.NewLivenessReader(t)
	r.EXPECT().LivenessFor(mock.Anything, mock.Anything).Return(m, err)
	return r
}

func TestServer_AgentActivity(t *testing.T) {
	id := bson.NewObjectID()
	at := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	live := model.LivenessMap{id: {State: model.LivenessActive, LastEventAt: at, LastTool: "mcp__iamhero__claim_task", Machine: "mac", Sessions: 2}}

	s := &Server{cfg: Config{Liveness: liveness(t, live, nil), Logger: zap.NewNop()}}
	got := s.agentActivity(context.Background(), id)
	require.NotNil(t, got)
	assert.Equal(t, AgentActivityView{State: "active", LastEventAt: "2026-11-26T12:00:00Z", LastTool: "claim_task", Machine: "mac", Sessions: 2}, *got)

	assert.Nil(t, s.agentActivity(context.Background(), bson.NewObjectID()), "no session: field omitted")

	s = &Server{cfg: Config{Liveness: liveness(t, nil, errors.New("db down")), Logger: zap.NewNop()}}
	assert.Nil(t, s.agentActivity(context.Background(), id), "a read failure drops the field, not the tool")

	s = &Server{cfg: Config{Logger: zap.NewNop()}}
	assert.Nil(t, s.agentActivity(context.Background(), id), "not configured")
}

func TestTaskView_AgentActivityJSON(t *testing.T) {
	b, err := jsonMarshal(TaskView{Key: "HERO-1"})
	require.NoError(t, err)
	assert.NotContains(t, b, "agent_activity")
}

func jsonMarshal(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
