package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestWake_OffAndPaused(t *testing.T) {
	s := newWakes(t)
	require.NoError(t, s.svc.SetPaused(s.ctx, s.project, true))
	s.set.Paused = true
	s.skip += time.Second
	s.happen(coreReview("DEMO-2"), model.Event{Kind: model.EventClosed, TaskKey: "DEMO-3", Status: taskmodel.StatusDone, ClosedAt: s.now()})
	s.skip += 3 * time.Hour
	assert.True(t, s.wake().Over)
	assert.Len(t, s.texts, 1)

	require.NoError(t, s.svc.SetPaused(s.ctx, s.project, false))
	s.set.Paused, s.set.WokenAt, s.set.WokenBy = false, s.now(), model.EventResumed
	s.wake()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "ended the pause")
	assert.Contains(t, s.woke(), "DEMO-2 was handed over")
	assert.NotContains(t, s.woke(), "DEMO-3", "it is closed")
	coreLive(s)
	s.wake()
	assert.Len(t, s.texts, 2)
	s.end(true)
	coreGone(s)

	in := worldInput()
	in.On = false
	s.save(in)
	assert.False(t, s.saved().set.On)
	s.set.On = false
	s.happen(coreReview("DEMO-4"))
	s.skip += 3 * time.Hour
	assert.True(t, s.wake().Over)
	assert.Len(t, s.texts, 2)
}

// At the limit nothing starts before the next day; the looks go on at the heartbeat.
func TestWake_LimitWaitsForTheNextDay(t *testing.T) {
	s := newWakes(t)
	s.spends(9, 0)
	s.happen(coreReview("DEMO-2"))
	next := s.next()
	if len(next.Unsent) > 0 { // the notice is kept first, the next look gives it
		var err error
		next, err = s.svc.Wake(s.ctx, s.project, next.Unsent)
		require.NoError(t, err)
	}
	assert.Len(t, s.texts, 1)
	midnight := s.now().Truncate(24*time.Hour).AddDate(0, 0, 1)
	assert.False(t, next.At.After(midnight))
	assert.True(t, next.At.Equal(midnight) || next.At.Sub(s.now()) > 59*time.Minute, next.At)
	assert.Equal(t, []model.Notice{model.NoticeStopped}, s.kinds())
}

// The message has a line for each kind of event.
func TestWake_Events(t *testing.T) {
	s := newWakes(t)
	with := func(kind model.EventKind, key, detail, status string) model.Event {
		return model.Event{Kind: kind, TaskKey: key, Detail: detail, Status: status}
	}
	why := coreTold(s,
		coreEvent(model.EventReady, "DEMO-20"), with(model.EventClosed, "DEMO-21", "", taskmodel.StatusDone), with(model.EventBack, "DEMO-25", "", taskmodel.StatusTodo),
		model.Event{Kind: model.EventUntaken, TaskKey: "DEMO-26", SessionID: "s1"}, coreEvent(model.EventNoVerdict, "DEMO-27"), with(model.EventAnswer, "DEMO-28", "q1", ""),
		with(model.EventVerdict, "DEMO-30", taskmodel.ReviewBack, ""), coreEvent(model.EventCommand, "DEMO-30"), coreEvent(model.EventPosition, "DEMO-30"),
		model.Event{Kind: model.EventStuck, TaskKey: "DEMO-22", SessionID: "s7"}, model.Event{Kind: model.EventIdle, SessionID: "s1"},
		with(model.EventRead, "DEMO-40", taskmodel.ReadingReady, ""), with(model.EventRead, "DEMO-41", taskmodel.ReadingBack, ""), coreEvent(model.EventUnread, "DEMO-42"),
	)
	for _, want := range []string{
		"DEMO-20 can be started now", "DEMO-21 was closed (done)", "DEMO-25 came back from review (now todo)",
		"DEMO-26 was not taken in time by session s1", "DEMO-27 got no review verdict in time", "DEMO-28 has an answer of the owner to question q1",
		"DEMO-30 got a review verdict: back", "DEMO-30 has a command of the owner", "DEMO-30 has an answer to a decision", "DEMO-22 may be stuck: session s7", "session s1 is free",
		"DEMO-40 has its text reviewed", "DEMO-41 has a review of its text that sent it back", "DEMO-42 got no answer to the review of its text",
	} {
		assert.Contains(t, why, want)
	}
}

func TestWake_LooksAgainWhenAnAssignmentRunsOut(t *testing.T) {
	s := newWakes(t)
	ends := s.now().Add(10 * time.Minute)
	s.due = ends
	next := s.wake()
	assert.WithinDuration(t, ends.Add(3*time.Second), next.At, time.Second)
	s.skip += 10*time.Minute + later
	s.happen(model.Event{Kind: model.EventUntaken, TaskKey: "DEMO-2", SessionID: "s1", At: ends})
	s.wake()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 was not taken in time")
}

func TestWake_LooksAgainWhenAReaderGivesNoAnswer(t *testing.T) {
	s := newWakes(t)
	s.due = s.now().Add(10 * time.Minute)
	assert.WithinDuration(t, s.due.Add(3*time.Second), s.wake().At, time.Second)
}

func TestWake_ARunItStartedIsOver(t *testing.T) {
	s := newWakes(t)
	id := bson.NewObjectID()
	stranger := bson.NewObjectID()
	coreStranger(s, stranger)
	require.NoError(t, s.svc.Started(s.ctx, &model.Run{ProjectID: s.project, RunID: id, Role: model.RoleExecutor, TaskKey: "DEMO-2"}))
	assert.Equal(t, id, s.newest().RunID)
	for range 2 {
		project, ours, err := s.svc.RunEnded(s.ctx, id)
		require.NoError(t, err)
		require.True(t, ours)
		require.Equal(t, s.project, project)
	}
	coreNotAReview(s)
	_, ours, err := s.svc.RunEnded(s.ctx, stranger)
	require.NoError(t, err)
	assert.False(t, ours)
	assert.Contains(t, coreTold(s, coreEvent(model.EventRunOver, "DEMO-2")), "DEMO-2 has no live run any more")
}
