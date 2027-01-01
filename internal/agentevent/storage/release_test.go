//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
)

func TestRelease_OfTheFirstTaskLeavesTheSecond(t *testing.T) {
	for name, by := range map[string]told{"tool": byTool, "hook": byHook} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseRig(t)
			r.claim(0, "A")
			r.claim(60, "B")
			r.release(120, "A", by)
			r.works("B")
			assert.Equal(t, []string{"B"}, r.covers(121))
			r.hook(130, "Stop", "", "")
			r.works("B")
			r.release(180, "B", by)
			r.works("")
			assert.Equal(t, []string{"B"}, r.covers(180))
			assert.Empty(t, r.covers(181))
		})
	}
}

func TestRelease_ReopensTheTaskStillHeld(t *testing.T) {
	for name, by := range map[string]told{"tool": byTool, "hook": byHook, "hook of an old plugin": byOldHook} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseRig(t)
			r.claim(0, "A")
			r.claim(60, "B")
			r.release(120, "B", by)
			r.works("A")
			r.hook(121, "PostToolUse", "Bash", "")
			r.works("A")
			r.release(122, "A", by)
			r.works("")
			assert.Equal(t, []string{"B"}, r.covers(119))
			assert.Equal(t, []string{"B"}, r.covers(120))
			assert.Equal(t, []string{"A"}, r.covers(120.001))
			assert.Equal(t, []string{"A"}, r.covers(121))
			assert.Empty(t, r.covers(122.001))
		})
	}
}

// The usage that the pages show is summed from these intervals.
func TestRelease_UsageOfBothTasks(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.release(120, "B", byTool)
	r.release(122, "A", byTool)
	tr, err := service.NewTranscriptService(service.TranscriptConfig{Transcripts: r.store, Intervals: r.store, Tasks: mapTasks(r.tasks), Logger: zap.NewNop(), Clock: func() time.Time { return r.now }})
	require.NoError(t, err)
	in := &model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{turn(3, "after")}, Usage: &[]model.UsageInput{}}
	for sec, out := range map[float64]int64{119: 1, 120: 10, 120.001: 100, 121: 1000, 123: 10000} {
		*in.Usage = append(*in.Usage, model.UsageInput{At: r.at(sec).Format(time.RFC3339Nano), Model: "m", Out: out})
	}
	_, err = tr.Save(r.ctx, in, "mac")
	require.NoError(t, err)
	for key, want := range map[string]int64{"A": 1100, "B": 11} {
		id := r.tasks[key].ID
		used, err := tr.UsageForTasks(r.ctx, []bson.ObjectID{id})
		require.NoError(t, err)
		require.Len(t, used[id].Models, 1, key)
		assert.Equal(t, want, used[id].Models[0].Out, key)
	}
}

// A second path, or the same one again, does not move what the first one set.
func TestRelease_ToldTwice(t *testing.T) {
	for name, by := range map[string][]told{
		"tool, hook": {byTool, byHook}, "hook, tool": {byHook, byTool}, "tool, old hook": {byTool, byOldHook},
		"tool twice": {byTool, byTool}, "hook twice": {byHook, byHook}, "old hook twice": {byOldHook, byOldHook},
	} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseRig(t)
			r.claim(0, "A")
			r.claim(60, "B")
			r.release(120, "B", by...)
			r.works("A")
			ivs, err := r.store.IntervalsForSession(r.ctx, "s1")
			require.NoError(t, err)
			require.Len(t, ivs, 3)
			assert.Equal(t, base.Add(120*time.Second), ivs[1].To.UTC())
			assert.Equal(t, model.StartAfter(base.Add(120*time.Second)), ivs[2].From.UTC())
			assert.Equal(t, ivs[0].BindID, ivs[2].BindID, "it stands for the old claim")
		})
	}
}

func TestRelease_AfterTheEnd(t *testing.T) {
	for name, by := range map[string]told{"tool": byTool, "hook": byHook, "old hook": byOldHook} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseRig(t)
			r.claim(0, "A")
			r.claim(60, "B")
			r.hook(120, "SessionEnd", "", "")
			r.works("")
			r.release(121, "B", by)
			r.works("")
		})
	}
}

func TestRelease_OfATaskClaimedAgain(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.release(120, "B", byTool)
	r.claim(125, "B")
	byHook(r, 126, "B")
	r.works("B")
	byOldHook(r, 127, "")
	r.works("B")
	assert.Equal(t, []string{"B"}, r.covers(126.5))
}

// Rows from before the claim ids have none.
func TestRelease_WithoutClaimIDs(t *testing.T) {
	r := newReleaseRig(t)
	for i, key := range []string{"A", "B"} {
		r.lease(key, "tok#s1", float64(60*i))
		b := model.Binding{TaskID: r.tasks[key].ID, TaskKey: key}
		at := r.at(float64(60 * i))
		require.NoError(t, r.store.ApplySession(r.ctx, &model.SessionUpdate{SessionID: "s1", At: at, Bind: &b}))
		require.NoError(t, r.store.BindInterval(r.ctx, "s1", b, at))
	}
	r.release(120, "B", byTool, byHook)
	r.works("A")
	assert.Equal(t, []string{"A"}, r.covers(121))
}

// Without a hook there is no session row: the intervals alone tell.
func TestRelease_OfASessionWithoutAHook(t *testing.T) {
	r := newReleaseRig(t)
	for i, key := range []string{"A", "B"} {
		r.lease(key, "tok#s1", float64(60*i))
		b := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks[key].ID, TaskKey: key}
		require.NoError(t, r.store.BindInterval(r.ctx, "s1", b, r.at(float64(60*i))))
	}
	r.release(120, "B", byTool)
	assert.Equal(t, []string{"A"}, r.covers(121))
	r.release(130, "A", byTool)
	assert.Empty(t, r.covers(131))
}
