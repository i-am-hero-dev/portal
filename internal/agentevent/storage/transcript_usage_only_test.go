//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// A Codex session sends its tokens and no conversation: the task that claimed
// it shows them without a price, sending again counts nothing twice, and no
// list offers a conversation to read.
func TestMongoStorage_UsageOnlySession(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_usageonly")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	a := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks{a.Key: a}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	at := func(m int) string { return base.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
	none := 0
	send := func(sid string, usage ...model.UsageInput) {
		t.Helper()
		_, serr := tr.Save(ctx, &model.TranscriptInput{SessionID: sid, UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
		require.NoError(t, serr)
	}
	before := model.UsageInput{At: at(0), Model: "gpt-a", In: 999, Out: 999}
	first := model.UsageInput{At: at(2), Model: "gpt-a", In: 40, Out: 10, CacheRead: 60}
	second := model.UsageInput{At: at(3), Model: "gpt-a", In: 5, Out: 1, Sidechain: true}

	// Sent before the claim, as for any session: it would expire unclaimed.
	send("codex-t1", before)
	require.NoError(t, store.BindInterval(ctx, "codex-t1", model.Binding{TaskID: a.ID, TaskKey: a.Key}, base.Add(time.Minute)))
	send("codex-t1", before, first)
	send("codex-t1", before, first)
	send("codex-t1", before, first, second)
	send("codex-t1", before, first) // an older upload that arrives late

	sum, err := usageForTask(ctx, tr, a.ID)
	require.NoError(t, err)
	require.Len(t, sum.Models, 1)
	assert.Equal(t, model.Tokens{In: 45, Out: 11, CacheRead: 60}, sum.Models[0].Tokens)
	assert.Equal(t, 2, sum.Models[0].Answers)
	assert.False(t, sum.Models[0].Priced)
	assert.Equal(t, 2, sum.UnpricedAnswers)
	assert.Equal(t, 1, sum.Sessions)
	assert.Zero(t, sum.Unknown)
	doc, err := store.FindTranscript(ctx, "codex-t1")
	require.NoError(t, err)
	assert.Nil(t, doc.ExpireAt, "a claimed session is kept")

	list, err := tr.SessionsForTask(ctx, a.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = tr.Turns(ctx, &model.TurnsQuery{SessionID: "codex-t1", TaskID: &a.ID})
	assert.ErrorContains(t, err, "not found")

	// It never replaces a stored conversation.
	_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{turn(1, "go")}}, "mac")
	require.NoError(t, err)
	send("s1", second)
	kept, err := store.TurnsRange(ctx, "s1", 0, 10)
	require.NoError(t, err)
	assert.Len(t, kept, 1)
	doc, err = store.FindTranscript(ctx, "s1")
	require.NoError(t, err)
	assert.False(t, doc.UsageKnown)
}
