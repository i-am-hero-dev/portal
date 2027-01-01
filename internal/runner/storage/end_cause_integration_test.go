//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestMongo_KeepCauseOnce(t *testing.T) {
	runs, ctx := NewRunStorage(dockermongo.OwnDatabase(t)), t.Context()
	now := utc.Now().Truncate(time.Millisecond)
	r := &model.Run{TenantID: "alice", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Mode: model.ModeAuto, State: model.RunFailed, Reason: "agent turn failed", CommitReview: &model.CommitReview{SHA: "a1b2c3d4"}, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r))

	// A text that looks like a path of the document is stored as it is.
	for _, cause := range []string{"$reason stopped it", "something else"} {
		kept, err := runs.KeepCause(ctx, "alice", r.ID, cause)
		require.NoError(t, err)
		assert.Equal(t, "$reason stopped it", kept)
	}
	got, err := runs.Get(ctx, "alice", r.ID)
	require.NoError(t, err)
	assert.Equal(t, "$reason stopped it", got.Reason)
	assert.Equal(t, "a1b2c3d4", got.CommitReview.SHA, "the rest stays")
	_, err = runs.KeepCause(ctx, "bob", r.ID, "x")
	require.Error(t, err)
}

func TestMongo_EndTrail(t *testing.T) {
	store, ctx := NewSessionStore(dockermongo.OwnDatabase(t)), t.Context()
	run := &model.Run{TenantID: "alice", ID: bson.NewObjectID()}
	row := func(seq int64, kind agent.EventKind) model.SessionEvent {
		return model.SessionEvent{Seq: seq, Kind: string(kind)}
	}
	batch := func(tenantID string, expires time.Time, rows ...model.SessionEvent) {
		_, err := store.coll.InsertOne(ctx, sessionBatch{ID: bson.NewObjectID(), Tenant: tenantID, Run: run.ID, Events: rows, Expires: expires})
		require.NoError(t, err)
	}
	later := utc.Now().Add(time.Hour)
	batch("alice", later, row(1, agent.EventText), row(2, agent.EventApproval))
	batch("alice", later, row(3, agent.EventApprovalDone), row(4, agent.EventTurnEnd))
	batch("bob", later, row(5, agent.EventApproval))
	batch("alice", utc.Now().Add(-time.Hour), row(6, agent.EventApproval))

	got, err := store.EndTrail(ctx, run)
	require.NoError(t, err)
	seqs := make([]int64, len(got))
	for i := range got {
		seqs[i] = got[i].Seq
	}
	assert.ElementsMatch(t, []int64{2, 3, 4}, seqs)
}
