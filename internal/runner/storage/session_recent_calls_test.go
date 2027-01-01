//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestRecentCalls(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_recent_calls")
	run := bson.NewObjectID()
	batch := func(tenantID string, last int64, kinds ...string) bson.M {
		events := make(bson.A, 0, len(kinds))
		for i, kind := range kinds {
			seq := last - int64(len(kinds)-1-i)
			events = append(events, bson.M{"kind": kind, "key": kind, "seq": seq, "payload": "{}"})
		}
		return bson.M{"tenantID": tenantID, "runID": run, "leaseEpoch": 1, "confirmed": last, "first": last - int64(len(kinds)) + 1, "events": events}
	}
	_, err := ses.Collection("runner_session_events").InsertMany(context.Background(), []any{
		batch("alice", 3, "tool_use", "tool_result", "text"), batch("alice", 6, "text", "text", "text"),
		batch("alice", 9, "tool_use", "tool_result", "tool_use"), batch("bob", 12, "tool_use", "tool_use", "tool_use"),
	})
	require.NoError(t, err)
	seqs := func(limit int) (out []int64) {
		got, err := storage.NewSessionStore(ses).RecentCalls(tenant.Set(context.Background(), "alice"), run, limit)
		require.NoError(t, err)
		for i := range got {
			out = append(out, got[i].Seq)
		}
		return out
	}
	assert.Equal(t, []int64{9, 8, 7, 2, 1}, seqs(10), "calls and answers only, the newest first")
	assert.Equal(t, []int64{9, 8, 7}, seqs(2), "with the answers to the calls it returns")
}
