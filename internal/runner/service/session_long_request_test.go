package service

import (
	"context"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service/mocks"
)

// The runner can be lost before the request ends: the name has to survive the cut by itself.
func TestIngest_ALongRequestKeepsItsToolName(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	run := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", RunnerID: &rn.ID, State: model.RunRunning, LeaseEpoch: 1}
	runs := runnermocks.NewRunStorage(t)
	runs.EXPECT().Get(mock.Anything, "alice", run.ID).Return(run, nil)
	store := mocks.NewSessionStore(t)
	var rows []model.SessionEvent
	store.EXPECT().Publish(mock.Anything, run, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, in []model.SessionEvent, _ model.SessionRange) (proto.SessionAck, error) {
			rows = in
			return proto.SessionAck{}, nil
		})
	input := []byte(`"secret-token ` + strings.Repeat("x", proto.MaxSessionEventBytes) + `"`)
	batch := proto.SessionBatch{LastSeq: 1, Events: []agent.Event{
		{Seq: 1, Kind: agent.EventApproval, Approval: &agent.Approval{ID: "a", Tool: "Bash", Input: input}},
	}}
	ctx := proto.WithLeaseEpoch(t.Context(), 1)
	_, err := SessionEvents{Runs: runs, Store: store}.Ingest(ctx, rn, run.ID.Hex(), batch)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].Truncated)
	assert.Equal(t, "Bash", rows[0].Tool)
	cause := model.EndCause(run, rows)
	assert.Equal(t, "it waited for a person to allow the tool Bash, and nobody answered", cause)
}
