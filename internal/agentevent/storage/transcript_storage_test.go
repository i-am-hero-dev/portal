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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// mapTasks resolves task keys from a map (the oneTask helper holds one task).
type mapTasks map[string]*taskmodel.Task

func (m mapTasks) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	if t, ok := m[key]; ok {
		return t, nil
	}
	return nil, errx.NotFound("task not found")
}

var base = time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

func turn(min int, text string) model.TurnInput {
	return model.TurnInput{At: base.Add(time.Duration(min) * time.Minute).Format(time.RFC3339), Role: "user", Text: text}
}

// TestMongoStorage_Transcripts runs the whole path against real Mongo: the
// unique + TTL indexes, upsert idempotency, "older upload loses", $slice
// paging, the interval split of one session over two tasks, and the
// retention rule (expireAt until a task claims the session, then none).
func TestMongoStorage_Transcripts(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agenttranscripts")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "idempotent")

	idx, err := ses.Collection("agent_transcripts").Indexes().List(context.Background())
	require.NoError(t, err)
	var specs []bson.M
	require.NoError(t, idx.All(context.Background(), &specs))
	ttl := false
	for _, s := range specs {
		if s["name"] == "expireAt_1" {
			ttl = true
			assert.EqualValues(t, 0, s["expireAfterSeconds"], "the TTL monitor removes at expireAt itself")
		}
	}
	require.True(t, ttl, "TTL index on agent_transcripts.expireAt")

	a := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	b := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-2"}
	clk := base
	tasks := mapTasks{a.Key: a, b.Key: b}
	events, err := service.New(service.Config{Storage: store, Tasks: tasks, Intervals: store, Logger: zap.NewNop(), Clock: func() time.Time { return clk }})
	require.NoError(t, err)
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: tasks, Logger: zap.NewNop(), Clock: func() time.Time { return clk }})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	at := func(min int, event, tool, key string) {
		t.Helper()
		clk = base.Add(time.Duration(min) * time.Minute)
		_, ierr := events.Ingest(ctx, &agentevent.IngestInput{Payload: hook(event, tool, key), Machine: "mac"})
		require.NoError(t, ierr)
	}
	save := func(turns ...model.TurnInput) {
		t.Helper()
		_, serr := tr.Save(ctx, &model.TranscriptInput{SessionID: "s1", Cwd: "/repo", Turns: turns}, "mac")
		require.NoError(t, serr)
	}
	find := func() *model.Transcript {
		t.Helper()
		doc, ferr := store.FindTranscript(ctx, "s1")
		require.NoError(t, ferr)
		return doc
	}

	// Unlinked session: expireAt = lastAt + 30 days; two saves, one document.
	save(turn(1, "one"), turn(2, "two"))
	save(turn(1, "one"), turn(2, "two"))
	n, err := ses.Collection("agent_transcripts").CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "upsert by session id")
	doc := find()
	require.NotNil(t, doc.ExpireAt)
	assert.WithinDuration(t, base.Add(2*time.Minute).Add(model.RawRetention), *doc.ExpireAt, time.Second)
	assert.Empty(t, doc.Turns, "the list read does not load turns")

	// A late, older upload does not roll the record back.
	save(turn(1, "one"))
	assert.Len(t, find().TurnTimes, 2)

	// Claim A: the transcript that was uploaded earlier stops expiring.
	at(3, "PostToolUse", model.ToolClaimTask, "HERO-1")
	assert.Nil(t, find().ExpireAt, "claiming the session keeps its earlier transcript")
	at(10, "PostToolUse", model.ToolReleaseTask, "HERO-1")
	at(12, "PostToolUse", model.ToolClaimTask, "HERO-2")
	at(30, "SessionEnd", "", "")
	save(turn(1, "one"), turn(2, "two"), turn(5, "a-work"), turn(8, "a-more"), turn(11, "gap"), turn(15, "b-work"), turn(20, "b-more"))
	assert.Nil(t, find().ExpireAt, "a linked session stays linked on re-upload")

	page := func(q model.TurnsQuery) *model.TurnsPage {
		t.Helper()
		q.SessionID = "s1"
		p, perr := tr.Turns(ctx, &q)
		require.NoError(t, perr)
		return p
	}
	texts := func(p *model.TurnsPage) []string {
		out := make([]string, 0, len(p.Turns))
		for _, x := range p.Turns {
			out = append(out, x.Text)
		}
		return out
	}
	// Turn "one"/"two" came before the claim of A at minute 3, so A starts at 3.
	assert.Equal(t, []string{"a-work", "a-more"}, texts(page(model.TurnsQuery{TaskID: &a.ID})))
	assert.Equal(t, []string{"b-work", "b-more"}, texts(page(model.TurnsQuery{TaskKey: "HERO-2"})))
	assert.Equal(t, 7, page(model.TurnsQuery{TaskID: &a.ID, Whole: true}).Total)
	p := page(model.TurnsQuery{TaskID: &a.ID, Whole: true, Offset: 5, Limit: 5})
	assert.Equal(t, []string{"b-work", "b-more"}, texts(p), "$slice paging over the stored array")

	list, err := tr.SessionsForTask(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 2, list[0].Turns)
	assert.Equal(t, model.LivenessIdle, list[0].State, "SessionEnd was the last event")

	// The batch read equals the one-task read, and costs the same number of
	// commands for 2 tasks as for 25.
	byTask, err := tr.SessionsForTasks(ctx, []bson.ObjectID{a.ID, b.ID})
	require.NoError(t, err)
	for _, tk := range []*taskmodel.Task{a, b} {
		one, oerr := tr.SessionsForTask(ctx, tk.ID)
		require.NoError(t, oerr)
		assert.Equal(t, one, byTask[tk.ID], tk.Key)
	}
	many := []bson.ObjectID{a.ID, b.ID}
	for len(many) < 25 {
		many = append(many, bson.NewObjectID())
	}
	opsFor := func(ids []bson.ObjectID) int64 {
		octx, stats := mg.WithOpStats(ctx)
		_, serr := tr.SessionsForTasks(octx, ids)
		require.NoError(t, serr)
		return stats.Ops()
	}
	assert.Equal(t, opsFor([]bson.ObjectID{a.ID, b.ID}), opsFor(many))

	// Tenant isolation.
	other := tenant.Set(context.Background(), "u2")
	_, err = store.FindTranscript(other, "s1")
	assert.ErrorIs(t, err, agentevent.ErrTranscriptNotFound)
	ivs, err := store.IntervalsForSession(other, "s1")
	require.NoError(t, err)
	assert.Empty(t, ivs)
}

func TestMongoStorage_TranscriptAppendCompareAndSwap(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_transcript_append")
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
	st := storage.NewMongoStorage(ses)
	require.NoError(t, st.EnsureIndexes(ctx))

	a, b := []model.TurnInput{turn(1, "first")}, []model.TurnInput{turn(2, "second")}
	tr, err := model.NewTranscript(&model.TranscriptInput{SessionID: "session", Turns: a}, "mac", base)
	require.NoError(t, err)
	from, err := (model.TranscriptCursor{}).Extend(a)
	require.NoError(t, err)
	tr.Source = &from
	require.NoError(t, st.UpsertTranscript(ctx, tr))

	tail, err := model.NewTranscript(&model.TranscriptInput{SessionID: "session", Turns: b}, "mac", base)
	require.NoError(t, err)
	to, err := from.Extend(b)
	require.NoError(t, err)
	tail.Source, tail.StartedAt = &to, tr.StartedAt
	wrote, err := st.AppendTranscript(ctx, from, tail)
	require.NoError(t, err)
	require.True(t, wrote)
	wrote, err = st.AppendTranscript(ctx, from, tail)
	require.NoError(t, err)
	require.False(t, wrote, "a retry cannot append the same tail twice")
	got, err := st.TurnsRange(ctx, "session", 0, 20)
	require.NoError(t, err)
	require.Equal(t, append(tr.Turns, tail.Turns...), got)
	require.NoError(t, st.ClearTranscriptCursor(ctx, "session", from))
	current, err := st.FindTranscript(ctx, "session")
	require.NoError(t, err)
	require.Equal(t, &to, current.Source, "a rejected old upload cannot clear a newer cursor")
	require.NoError(t, st.ClearTranscriptCursor(ctx, "session", to))
	current, err = st.FindTranscript(ctx, "session")
	require.NoError(t, err)
	require.Nil(t, current.Source)
	kept, err := st.TurnsRange(ctx, "session", 0, 20)
	require.NoError(t, err)
	require.Equal(t, got, kept, "a reset preserves the last cleaned snapshot")
}
