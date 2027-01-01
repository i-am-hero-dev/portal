//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Upload A stores its transcript, B overtakes it with a newer one and its sums,
// and only then A gets to write its sums: those of B stay.
func TestSessionTokens_ALateWriteOfAnOlderUploadIsRefused(t *testing.T) {
	store := NewMongoStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "alice")
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", At: at}))
	upload := func(last time.Time, out int64, cursor string) *model.Transcript {
		return &model.Transcript{SessionID: "s1", StartedAt: at, LastAt: last, UsageKnown: true, UsageThrough: &last, Turns: []model.Turn{}, TurnTimes: []time.Time{},
			Source: &model.TranscriptCursor{Count: 1, Digest: cursor},
			Usage:  []model.UsageEntry{{At: at, Model: "claude-opus-5-6", Tokens: model.Tokens{Out: out}}}}
	}
	total := func() int64 {
		t.Helper()
		s, err := store.FindSession(ctx, "s1")
		require.NoError(t, err)
		return s.Tokens.Total()
	}
	a := upload(at.Add(time.Minute), 5, "a")
	written, err := store.putTranscript(ctx, a)
	require.NoError(t, err)
	require.NotNil(t, written)
	require.NoError(t, store.UpsertTranscript(ctx, upload(at.Add(time.Minute), 9, "b"))) // the same last answer, so only the order tells them apart
	require.NoError(t, store.keepTokens(ctx, a, *written))
	require.EqualValues(t, 9, total())

	applied, err := store.AppendTranscript(ctx, model.TranscriptCursor{Count: 1, Digest: "b"}, upload(at.Add(2*time.Minute), 12, "c"))
	require.NoError(t, err)
	require.True(t, applied)
	require.NoError(t, store.keepTokens(ctx, a, *written))
	require.EqualValues(t, 12, total(), "a suffix counts as a later write too")
}
