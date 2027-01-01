package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Nothing stands still: the check is on the card, and no run starts.
func TestWake_AFreeHeartbeat(t *testing.T) {
	s := newWakes(t)
	known := s.checkedKnown()
	assert.Empty(t, s.wrote.checked)
	s.skip += 62 * time.Minute
	next := s.wake()
	require.Len(t, s.texts, 1)
	require.Len(t, s.wrote.checked, 1)
	assert.WithinDuration(t, s.now(), s.wrote.checked[0], time.Minute)
	assert.Equal(t, []int{0}, *known)
	assert.WithinDuration(t, s.now().Add(time.Hour), next.At, time.Minute)

	// The next check is a heartbeat later, also when something woke it before.
	s.set.CheckedAt = s.now() // as stored
	s.skip += 30 * time.Minute
	next = s.wake()
	assert.Len(t, s.wrote.checked, 1)
	assert.WithinDuration(t, s.now().Add(30*time.Minute), next.At, time.Minute)

	s.stuckHandOver("DEMO-3")
	s.skip += later
	s.wake()
	require.Len(t, s.texts, 2, "an event starts a run as before")
}

// A run is told of what stands still once, and again after 6 hours. A run that
// did not finish was told of nothing.
func TestWake_AStuckTaskIsNamedOnce(t *testing.T) {
	s := newWakes(t)
	known, since := s.checkedKnown(), s.toldSince()
	s.stuck = []model.Event{stuckNobody("DEMO-2", s.now())}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 can be worked on and nobody does (now in_progress)")
	s.end(false)
	s.beat()
	require.Len(t, s.texts, 3, "that run was lost")
	assert.Contains(t, s.woke(), "DEMO-2 can be worked on")
	s.finishTold(about(model.EventNobody, "DEMO-2"))
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Equal(t, []int{1}, *known)

	s.stuck = append(s.stuck, stuckNobody("DEMO-3", s.now()))
	s.beat()
	require.Len(t, s.texts, 4)
	assert.Contains(t, s.woke(), "DEMO-3 can be worked on")
	assert.NotContains(t, s.woke(), "DEMO-2")
	s.finishTold(about(model.EventNobody, "DEMO-3"))
	s.skip += 6 * time.Hour
	s.earlier = nil // both runs are older than that
	s.wake()
	assert.WithinDuration(t, s.now().Add(-6*time.Hour), *since, time.Minute)
	require.Len(t, s.texts, 5)
	assert.Contains(t, s.woke(), "DEMO-2 can be worked on")
	s.finishTold(about(model.EventNobody, "DEMO-2"), about(model.EventNobody, "DEMO-3"))

	// Somebody had it since: that is new.
	s.stuck[0].At = s.now().Add(10 * time.Minute)
	s.beat()
	require.Len(t, s.texts, 6)
	assert.Contains(t, s.woke(), "DEMO-2 can be worked on")
}

// nobodyOn are the reasons of the tasks from DEMO-from up to DEMO-to that nobody works on.
func nobodyOn(from, to int) []model.Reason {
	var out []model.Reason
	for i := from; i < to; i++ {
		out = append(out, about(model.EventNobody, fmt.Sprintf("DEMO-%d", i)))
	}
	return out
}

// More than one run can be told of: the others come with the next heartbeat.
func TestWake_ManyStuckTasks(t *testing.T) {
	s := newWakes(t)
	for i := range 25 {
		s.stuck = append(s.stuck, stuckNobody(fmt.Sprintf("DEMO-%d", 20+i), s.now()))
	}
	s.beat()
	require.Len(t, s.texts, 2)
	s.finishTold(nobodyOn(20, 40)...)
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-44 ")
	assert.NotContains(t, s.woke(), "DEMO-20 ")
	s.finishTold(nobodyOn(40, 45)...)
	s.beat()
	assert.Len(t, s.texts, 3)
}

// Each thing that the check finds has its own words in the message.
func TestWake_WhatIsStuck(t *testing.T) {
	s := newWakes(t)
	at := s.now()
	of := func(kind model.EventKind, key, session string) model.Event {
		return model.Event{Kind: kind, TaskKey: key, SessionID: session, At: at}
	}
	s.stuck = []model.Event{
		stuckUnreviewed("DEMO-20", at), stuckUnclosed("DEMO-23", "", at), stuckUnclosed("DEMO-24", "Missing is a production check that passes", at),
		of(model.EventUntaken, "DEMO-30", "s1"), of(model.EventUnclaimed, "DEMO-31", "free"), stuckNobody("DEMO-40", at),
		of(model.EventStuck, "DEMO-50", "s7"), of(model.EventRunOver, "DEMO-51", ""),
	}
	s.beat()
	require.Len(t, s.texts, 2)
	for _, want := range []string{
		"DEMO-20 is in review and nobody reviews it", "DEMO-23 has its ok, waits for nothing and is not closed", "DEMO-24 has its ok and is not closed. Missing is a production check that passes",
		"DEMO-30 was not taken in time by session s1", "DEMO-31 was handed to session free, which is free and did not take it", "DEMO-40 can be worked on and nobody does", "DEMO-50 may be stuck: session s7", "DEMO-51 has no live run any more",
	} {
		assert.Contains(t, s.woke(), want)
	}
}

// The check is asked about the goal, and about the whole project once the goal is closed.
func TestWake_NobodyOnTheGoal(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckNobody("DEMO-3", s.now())}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-3 can be worked on")
	require.NotNil(t, s.stuckFor)
	assert.Equal(t, "DEMO-1", s.stuckFor.Goal)
	assert.Equal(t, "DEMO", s.stuckFor.ProjectKey)
	assert.Equal(t, s.project, s.stuckFor.ProjectID)
	s.finishTold(about(model.EventNobody, "DEMO-3"))
	s.tasks["DEMO-1"].Status = taskmodel.StatusDone
	s.stuck = append(s.stuck, stuckNobody("DEMO-9", s.now()))
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-9 can be worked on")
}

// A task that somebody began and nobody has is named with the session that had it last.
func TestWake_ATaskInProgressWithoutAHolder(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventBack, TaskKey: "DEMO-2", Status: taskmodel.StatusInProgress})
	s.next()
	require.Contains(t, s.woke(), "DEMO-2 came back from review")
	s.end(true)
	left := stuckNobody("DEMO-2", s.now())
	left.SessionID = "author"
	s.stuck = []model.Event{left}
	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-2 can be worked on and nobody does, session author had it last")
}

// A task whose next step changed since it was last told is told again at once, also back to one
// that an older run heard, and then not for 6 hours.
func TestWake_AStuckTaskWithANewStepIsNews(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckUnreviewed("DEMO-2", s.now())}
	for i, step := range []struct {
		reportOnly, noCommit bool
		who, says            string
	}{
		{says: "DEMO-2 is in review and nobody reviews it"},
		{reportOnly: true, who: "report only", says: "start a report review"},
		{says: "DEMO-2 is in review and nobody reviews it"},
		{noCommit: true, who: "no commit", says: "so no review starts by itself"},
	} {
		s.stuck[0].ReportOnly, s.stuck[0].NoCommit = step.reportOnly, step.noCommit
		s.beat()
		require.Len(t, s.texts, i+2, "step %d", i)
		assert.Contains(t, s.woke(), step.says)
		s.finishTold(model.Reason{Kind: model.EventUnreviewed, TaskKey: "DEMO-2", Who: step.who})
		s.beat()
		require.Len(t, s.texts, i+2, "told with step %d already", i)
	}

	s.skip += 6 * time.Hour
	s.earlier = nil // the runs are older than that
	s.wake()
	assert.Len(t, s.texts, 6)
}

// A run reads up to a moment before it starts: what happens at or after it waits for the next
// heartbeat, whose run counts as told.
func TestWake_ATellingAtTheCutoffCountsOnce(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckUnreviewed("DEMO-2", s.now().Add(62*time.Minute))}
	s.beat()
	require.Len(t, s.texts, 1, "it is past what this look reads")
	s.beat()
	require.Len(t, s.texts, 2)
	s.finishTold(about(model.EventUnreviewed, "DEMO-2"))
	s.beat()
	assert.Len(t, s.texts, 2, "told once")
}
