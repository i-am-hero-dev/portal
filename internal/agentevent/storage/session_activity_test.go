//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestActivityOf_CountsTheEventsOfEachSession(t *testing.T) {
	_, ses := stallDB(t, "test_session_activity")
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	alice := tenant.Set(context.Background(), "alice")
	bob := actor.WithOwner(alice, "bob")
	now := time.Date(2026, 12, 20, 10, 2, 0, 0, time.UTC)
	event := func(ctx context.Context, id, hook string, at time.Time) {
		t.Helper()
		require.NoError(t, store.InsertEvent(ctx, &model.Event{SessionID: id, HookEvent: hook, ReceivedAt: at, Payload: bson.M{}}))
	}
	event(alice, "s1", model.HookPostToolUse, now)
	event(alice, "s1", model.HookPostToolUse, now.Add(-time.Minute))
	event(alice, "s1", model.HookUserPrompt, now.Add(-20*time.Minute))
	event(alice, "s1", model.HookStop, now.Add(-40*time.Minute))
	event(alice, "s1", model.HookPostToolUse, now.Add(-3*time.Hour))
	event(alice, "s2", model.HookPostToolUse, now)
	event(bob, "s3", model.HookPostToolUse, now)

	got, err := store.ActivityOf(alice, []string{"s1", "s3", "none"}, now)
	require.NoError(t, err)
	require.Len(t, got, 1, "not the session of another member, and not one that was not asked for")
	strip := got["s1"]
	assert.Equal(t, 2, strip.Busy(), "a stop is no work, and three hours ago is over")
	assert.Equal(t, 2, strip[model.ActivitySlots-1])
	assert.Equal(t, 1, strip[model.ActivitySlots-5])

	none, err := store.ActivityOf(alice, nil, now)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// The log of a session: its work, the newest first, with the errors marked and
// without what a tool answered; not for another member of the tenant.
func TestSessionEvents(t *testing.T) {
	_, ses := stallDB(t, "test_session_events")
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	alice := tenant.Set(context.Background(), "alice")
	now := time.Date(2026, 12, 20, 10, 2, 0, 0, time.UTC)
	for i, hook := range []string{model.HookUserPrompt, model.HookPostToolUse, model.HookPostToolUse, model.HookStop} {
		require.NoError(t, store.InsertEvent(alice, &model.Event{SessionID: "s1", HookEvent: hook, ToolName: "Bash", ReceivedAt: now.Add(time.Duration(i) * time.Minute), Failed: i == 2,
			Payload: bson.M{"tool_input": bson.M{"command": "make test", "other": "not read"}, "tool_response": "not read"}}))
	}
	require.NoError(t, store.InsertEvent(alice, &model.Event{SessionID: "s2", HookEvent: model.HookPostToolUse, ReceivedAt: now, Payload: bson.M{}}))
	got, err := store.SessionEvents(alice, "s1", 2)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.True(t, got[0].Failed)
	assert.False(t, got[1].Failed)
	assert.Equal(t, "make test", model.Summarize(&got[0]).Summary)
	assert.NotContains(t, got[0].Payload, "tool_response")
	other, err := store.SessionEvents(actor.WithOwner(alice, "bob"), "s1", 10)
	require.NoError(t, err)
	assert.Empty(t, other)
}

func TestSessionTokens_FollowTheTranscript(t *testing.T) {
	_, ses := stallDB(t, "test_session_tokens")
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "alice")
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", At: at}))
	total := func() int64 {
		t.Helper()
		s, err := store.FindSession(ctx, "s1")
		require.NoError(t, err)
		return s.Tokens.Total()
	}
	upload := func(last time.Time, known bool, out ...int64) *model.Transcript {
		tr := &model.Transcript{SessionID: "s1", StartedAt: at, LastAt: last, UsageKnown: known, UsageThrough: &last, Turns: []model.Turn{}, TurnTimes: []time.Time{}}
		for _, n := range out {
			tr.Usage = append(tr.Usage, model.UsageEntry{At: at, Model: "claude-opus-5-6", Tokens: model.Tokens{Out: n}})
		}
		return tr
	}
	assert.Zero(t, total())
	first := upload(at.Add(time.Minute), true, 5, 6)
	first.Source = &model.TranscriptCursor{Count: 1, Digest: "a"}
	require.NoError(t, store.UpsertTranscript(ctx, first))
	assert.EqualValues(t, 11, total())
	require.NoError(t, store.UpsertTranscript(ctx, upload(at, true, 1)))
	assert.EqualValues(t, 11, total(), "an older upload that comes late changes nothing")
	require.NoError(t, store.UpsertTranscript(ctx, upload(at.Add(2*time.Minute), false)))
	assert.EqualValues(t, 11, total(), "an upload that says nothing about usage changes nothing")

	withCursor := upload(at.Add(3*time.Minute), true, 5, 6)
	withCursor.Source = &model.TranscriptCursor{Count: 1, Digest: "a"}
	require.NoError(t, store.UpsertTranscript(ctx, withCursor))
	tail := upload(at.Add(4*time.Minute), true, 5, 6, 7)
	applied, err := store.AppendTranscript(ctx, model.TranscriptCursor{Count: 9, Digest: "x"}, tail)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.EqualValues(t, 11, total(), "a suffix that does not fit")
	applied, err = store.AppendTranscript(ctx, model.TranscriptCursor{Count: 1, Digest: "a"}, tail)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.EqualValues(t, 18, total())
}
