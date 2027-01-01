//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Two deliveries of a one-time message can overlap: a skip that comes last does not
// replace the success of the other. A repeating message shows its latest run.
func TestMongoStorage_RecordRunKeepsASuccessOfAOneTimeMessage(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(t.Context(), "alice")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	create := func(change func(*model.Reminder)) bson.ObjectID {
		r := &model.Reminder{ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), Channel: model.ChannelSession, Message: "run", At: &at, Enabled: true, StartIfNone: true}
		change(r)
		require.NoError(t, store.Create(ctx, r))
		return r.ID
	}
	read := func(id bson.ObjectID) *model.Reminder {
		r, err := store.FindByID(ctx, id)
		require.NoError(t, err)
		return r
	}
	status := func(id bson.ObjectID, s string) string {
		require.NoError(t, store.RecordRun(ctx, id, at, s, false))
		return read(id).LastStatus
	}
	skip, want := model.StatusSkippedNoSession, model.StatusStarted+"studio"

	once := create(func(*model.Reminder) {})
	require.Equal(t, want, status(once, want))
	require.Equal(t, want, status(once, skip+", none started: no agent runs left today"))
	early := create(func(*model.Reminder) {})
	require.Equal(t, skip, status(early, skip))
	require.Equal(t, want, status(early, want), "a success replaces an earlier skip")
	weekly := create(func(r *model.Reminder) { r.At, r.Cron, r.StartIfNone = nil, "0 9 * * 1", false })
	require.Equal(t, "sent to s-1", status(weekly, "sent to s-1"))
	require.Equal(t, skip, status(weekly, skip), "a repeating message shows its latest run")

	// What a run writes is read back: the time, the outcome and the failures in a row.
	for _, failed := range []bool{true, true} {
		require.NoError(t, store.RecordRun(ctx, weekly, at, "failed: down", failed))
	}
	got := read(weekly)
	require.Equal(t, at, *got.LastRunAt)
	require.Equal(t, "failed: down", got.LastStatus)
	require.Equal(t, 2, got.FailCount)
	require.Equal(t, "sent to s-2", status(weekly, "sent to s-2"))
	require.Zero(t, read(weekly).FailCount, "a run that worked ends the row of failures")
}
