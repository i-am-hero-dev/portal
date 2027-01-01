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

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// TestMongoStorage_TranscriptUsage: usage entries are stored with the
// transcript, read alone by UsageBySessions, and left out of every other read
// (lists and turn pages never pay for them). The task sum costs two commands.
func TestMongoStorage_TranscriptUsage(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentusage")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	a := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	clk := base
	tasks := mapTasks{a.Key: a}
	events, err := service.New(service.Config{Storage: store, Tasks: tasks, Intervals: store, Logger: zap.NewNop(), Clock: func() time.Time { return clk }})
	require.NoError(t, err)
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: tasks, Logger: zap.NewNop(), Clock: func() time.Time { return clk }})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	clk = base.Add(time.Minute)
	// The claim comes under the plugin's tool name, as from a real session.
	_, err = events.Ingest(ctx, &agentevent.IngestInput{Payload: hook("PostToolUse", "mcp__plugin_iamhero_iamhero__claim_task", "HERO-1"), Machine: "mac"})
	require.NoError(t, err)
	at := func(m int) string { return base.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
	_, err = tr.Save(ctx, &model.TranscriptInput{
		SessionID: "s1", Turns: []model.TurnInput{turn(2, "go"), turn(3, "more")},
		Usage: &[]model.UsageInput{
			{At: at(0), Model: "claude-opus-5-5", Out: 999}, // before the claim
			{At: at(2), Model: "claude-opus-5-5", In: 2, Out: 40, CacheRead: 9000, Cache1h: 300},
			{At: at(3), Model: "claude-opus-5-5", Out: 60, Fast: true, Sidechain: true},
		},
	}, "mac")
	require.NoError(t, err)

	got, err := store.UsageBySessions(ctx, []string{"s1", "missing"}, model.UsageRange{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].Known)
	require.Len(t, got[0].Usage, 3)
	assert.EqualValues(t, 300, got[0].Usage[1].Cache1h)
	assert.True(t, got[0].Usage[2].Fast)

	until := got[0].Usage[1].At
	part, err := store.UsageBySessions(ctx, []string{"s1"}, model.UsageRange{From: until, To: &until})
	require.NoError(t, err)
	require.Len(t, part, 1)
	require.Len(t, part[0].Usage, 1, "only the answers inside the range, both ends included")
	assert.EqualValues(t, 40, part[0].Usage[0].Out)
	assert.Equal(t, got[0].Through, part[0].Through, "coverage is the session's")

	one, err := store.FindTranscript(ctx, "s1")
	require.NoError(t, err)
	assert.Empty(t, one.Usage, "a single read leaves usage out")
	assert.True(t, one.UsageKnown)
	list, err := store.TranscriptsBySessions(ctx, []string{"s1"})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Empty(t, list[0].Usage, "a list read leaves usage out")

	octx, stats := mg.WithOpStats(ctx)
	sum, err := usageForTask(octx, tr, a.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 3, stats.Ops(), "the sessions, their intervals, the usage: nothing per session")
	require.Len(t, sum.Models, 2, "fast mode is summed apart; the answer before the claim is not counted")
	assert.True(t, sum.Models[0].Fast)
	assert.EqualValues(t, 60, sum.Models[0].Out)
	assert.False(t, sum.Models[1].Fast)
	assert.EqualValues(t, 40, sum.Models[1].Out)
	assert.EqualValues(t, 9000, sum.Models[1].CacheRead)

	other, err := store.UsageBySessions(tenant.Set(context.Background(), "u2"), []string{"s1"}, model.UsageRange{})
	require.NoError(t, err)
	assert.Empty(t, other, "tenant isolation")

	// An old hook uploads the same session later, without usage: the turns
	// move on, the stored usage stays.
	_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{turn(2, "go"), turn(3, "more"), turn(4, "again")}}, "mac")
	require.NoError(t, err)
	kept, err := store.UsageBySessions(ctx, []string{"s1"}, model.UsageRange{})
	require.NoError(t, err)
	require.Len(t, kept, 1)
	assert.True(t, kept[0].Known, "an upload without usage does not wipe it")
	assert.Len(t, kept[0].Usage, 3)
	require.NotNil(t, kept[0].Through)
	assert.True(t, kept[0].Through.Before(kept[0].LastAt), "the later turns are past the measured part")
	assert.Nil(t, kept[0].From, "nothing was cut")
	after, err := store.FindTranscript(ctx, "s1")
	require.NoError(t, err)
	assert.Len(t, after.TurnTimes, 3, "the turns of the later upload are stored")
}

// usageForTask is UsageForTasks for one task.
func usageForTask(ctx context.Context, tr agentevent.UsageReader, id bson.ObjectID) (model.TaskUsage, error) {
	all, err := tr.UsageForTasks(ctx, []bson.ObjectID{id})
	return all[id], err
}
