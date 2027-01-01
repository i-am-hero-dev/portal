//go:build integration

package storage_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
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

// A Codex session reviews two tasks one after another. Each task pays for its
// own review, at a full price, and the reviewer shows up nowhere else.
func TestMongoStorage_ReviewsCountForTheSpendOnly(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	one, two := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks{one.Key: one, two.Key: two}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	none, sid := 0, "codex-t1"
	var usage []model.UsageInput
	send := func(minutes ...int) {
		t.Helper()
		for _, m := range minutes {
			usage = append(usage, model.UsageInput{At: at(m).Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100})
		}
		_, serr := tr.Save(ctx, &model.TranscriptInput{SessionID: sid, UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
		require.NoError(t, serr)
	}
	review := func(task *taskmodel.Task, from, to int) error {
		return store.AddReviewInterval(ctx, sid, model.Binding{TaskID: task.ID, TaskKey: task.Key}, at(from), at(to))
	}

	send(0, 11, 12)
	doc, err := store.FindTranscript(ctx, sid)
	require.NoError(t, err)
	require.NotNil(t, doc.ExpireAt, "nothing needs it yet")
	require.NoError(t, review(one, 10, 20))
	doc, err = store.FindTranscript(ctx, sid)
	require.NoError(t, err)
	assert.Nil(t, doc.ExpireAt, "the spend needs it")
	// The second review was asked for while the first one was going on.
	send(20, 25, 29)
	require.NoError(t, review(two, 5, 30))
	send(40)
	doc, err = store.FindTranscript(ctx, sid)
	require.NoError(t, err)
	assert.Nil(t, doc.ExpireAt)

	sums, err := tr.UsageForTasks(ctx, []bson.ObjectID{one.ID, two.ID})
	require.NoError(t, err)
	for task, answers := range map[*taskmodel.Task]int{one: 3, two: 2} {
		s := sums[task.ID]
		require.Len(t, s.Models, 1, task.Key)
		assert.Equal(t, "gpt-6.3-astra", s.Models[0].Model)
		assert.True(t, s.Models[0].Priced)
		assert.Positive(t, s.Models[0].USD)
		assert.Equal(t, answers, s.Models[0].Answers, task.Key)
		assert.Equal(t, 1, s.Sessions)
		assert.Zero(t, s.Unknown)
		assert.Zero(t, s.UnpricedAnswers)
	}
	hours, err := store.HoursOfSession(ctx, sid)
	require.NoError(t, err)
	var usd float64
	for _, h := range hours {
		usd += h.USD
	}
	assert.InDelta(t, sums[one.ID].Models[0].USD+sums[two.ID].Models[0].USD, usd, 1e-9)

	ivs, err := store.IntervalsForTasks(ctx, []bson.ObjectID{one.ID, two.ID})
	require.NoError(t, err)
	assert.Empty(t, ivs, "a reviewer is no author")
	ivs, err = store.IntervalsForSession(ctx, sid)
	require.NoError(t, err)
	assert.Empty(t, ivs)
	ivs, err = store.IntervalsForProject(ctx, "DEMO", at(-60))
	require.NoError(t, err)
	assert.Empty(t, ivs)
	require.NoError(t, store.TouchChannel(ctx, sid, at(41)), "the session itself is known")
	held, err := store.WorkedOn(ctx, []bson.ObjectID{one.ID, two.ID})
	require.NoError(t, err)
	assert.Empty(t, held)
	list, err := tr.SessionsForTask(ctx, one.ID)
	require.NoError(t, err)
	assert.Empty(t, list)
}

// A session that reviews while it holds a task of its own is paid for once: the
// claim pays from its start on, the review only for the time before it.
func TestMongoStorage_AReviewDuringAClaimIsPaidOnce(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	own, before, within := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, store.BindInterval(ctx, "codex-t2", model.Binding{TaskID: own, TaskKey: "DEMO-1"}, at(10)))

	require.NoError(t, store.AddReviewInterval(ctx, "codex-t2", model.Binding{TaskID: before, TaskKey: "DEMO-2"}, at(5), at(20)))
	require.NoError(t, store.AddReviewInterval(ctx, "codex-t2", model.Binding{TaskID: within, TaskKey: "DEMO-3"}, at(12), at(25)))

	ivs, err := store.SpendIntervals(ctx, []bson.ObjectID{own, before, within})
	require.NoError(t, err)
	paid := map[int][]string{}
	for i := range ivs {
		for _, m := range []int{4, 6, 9, 10, 15, 22} {
			if ivs[i].Covers(at(m)) {
				paid[m] = append(paid[m], ivs[i].TaskKey)
			}
		}
	}
	assert.Equal(t, map[int][]string{6: {"DEMO-2"}, 9: {"DEMO-2"}, 10: {"DEMO-1"}, 15: {"DEMO-1"}, 22: {"DEMO-1"}}, paid)
}

// A session that claims a task right after its verdict: the claim reaches back a
// little, and the answer that posted the verdict is still paid for once.
func TestMongoStorage_AClaimRightAfterAReviewIsPaidOnce(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	reviewed, claimed := bson.NewObjectID(), bson.NewObjectID()
	verdict := base.Add(10 * time.Minute)
	require.NoError(t, store.AddReviewInterval(ctx, "codex-t4", model.Binding{TaskID: reviewed, TaskKey: "DEMO-1"}, base, verdict))
	require.NoError(t, store.BindInterval(ctx, "codex-t4", model.Binding{TaskID: claimed, TaskKey: "DEMO-2"}, verdict.Add(2*time.Second)))

	ivs, err := store.SpendIntervals(ctx, []bson.ObjectID{reviewed, claimed})
	require.NoError(t, err)
	require.Len(t, ivs, 2)
	for at, want := range map[time.Time]string{base.Add(time.Minute): "DEMO-1", verdict.Add(-time.Second): "DEMO-2"} {
		var paid []string
		for i := range ivs {
			if ivs[i].Covers(at) {
				paid = append(paid, ivs[i].TaskKey)
			}
		}
		assert.Equal(t, []string{want}, paid)
	}
}

// The verdict may come after the last upload of the reviewer: its hours are
// summed again all the same.
func TestMongoStorage_AReviewHasTheHoursSummedAgain(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks{task.Key: task}, Logger: zap.NewNop()})
	require.NoError(t, err)
	none := 0
	usage := []model.UsageInput{{At: base.Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100}}
	_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: "codex-t3", UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
	require.NoError(t, err)
	doc, err := store.FindTranscript(ctx, "codex-t3")
	require.NoError(t, err)
	summed := doc.UpdatedAt.Add(time.Millisecond)
	time.Sleep(5 * time.Millisecond)

	require.NoError(t, store.AddReviewInterval(ctx, "codex-t3", model.Binding{TaskID: task.ID, TaskKey: task.Key}, base.Add(-time.Minute), base.Add(time.Minute)))

	changed, err := store.UsageChanged(ctx, summed, time.Time{})
	require.NoError(t, err)
	require.Len(t, changed, 1)
	assert.Equal(t, "codex-t3", changed[0].SessionID)
}

// Verdicts and a claim that one session sends at the same moment: every answer is
// still paid for by one task.
func TestMongoStorage_ReviewsAtTheSameMomentArePaidOnce(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	for round := range 20 {
		sid := fmt.Sprintf("codex-p%d", round)
		tasks := map[string]*taskmodel.Task{}
		ids := make([]bson.ObjectID, 0, 5)
		for i := range 5 {
			k := &taskmodel.Task{ID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", i+1)}
			tasks[k.Key], ids = k, append(ids, k.ID)
		}
		tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: store, Intervals: store, Tasks: mapTasks(tasks), Logger: zap.NewNop()})
		require.NoError(t, err)
		none := 0
		usage := []model.UsageInput{
			{At: at(15).Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100},
			{At: at(20).Add(-time.Second).Format(time.RFC3339), Model: "gpt-6.3-astra", In: 1000, Out: 100},
		}
		_, err = tr.Save(ctx, &model.TranscriptInput{SessionID: sid, UsageOnly: true, Usage: &usage, UsageDropped: &none}, "mac")
		require.NoError(t, err)

		var wg sync.WaitGroup
		errs := make([]error, 5)
		for i := range 4 {
			wg.Go(func() {
				errs[i] = store.AddReviewInterval(ctx, sid, model.Binding{TaskID: ids[i], TaskKey: fmt.Sprintf("DEMO-%d", i+1)}, at(10), at(20))
			})
		}
		wg.Go(func() {
			errs[4] = store.BindInterval(ctx, sid, model.Binding{TaskID: ids[4], TaskKey: "DEMO-5"}, at(20))
		})
		wg.Wait()
		require.NoError(t, errors.Join(errs...))

		sums, err := tr.UsageForTasks(ctx, ids)
		require.NoError(t, err)
		answers, usd := 0, 0.0
		for _, s := range sums {
			for _, m := range s.Models {
				answers, usd = answers+m.Answers, usd+m.USD
			}
		}
		assert.Equal(t, 2, answers, "each answer on one task")
		assert.InDelta(t, 0.024, usd, 1e-9)
		hours, err := store.HoursOfSession(ctx, sid)
		require.NoError(t, err)
		summed := 0.0
		for _, h := range hours {
			summed += h.USD
		}
		assert.InDelta(t, 0.024, summed, 1e-9)
	}
}
