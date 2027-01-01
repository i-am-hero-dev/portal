package service_test

import (
	"errors"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// The only thing the run did fails to be stored. The page must not say that it
// changed nothing, and the next look stores it.
func TestReadLogs_AFailedWriteIsTriedAgain(t *testing.T) {
	r := newLogging(t)
	fails := 2
	r.write = func() error {
		if fails > 0 {
			fails--
			return errors.New("the database is down")
		}
		return nil
	}
	r.call("comment_task", map[string]any{"task_key": "DEMO-2"}, `{}`, false)
	r.send(agent.Event{Kind: agent.EventExited})
	r.whole = true
	r.run.EndedAt = r.now()
	require.Error(t, r.read())
	assert.True(t, r.log().Open)
	assert.False(t, r.log().ChangedNothing())
	require.Error(t, r.read())
	assert.False(t, r.log().ChangedNothing())
	require.NoError(t, r.read())
	assert.True(t, r.log().Known())
	require.Len(t, r.log().Steps, 1)
	assert.Equal(t, "DEMO-2", r.log().Steps[0].TaskKey)
}

// While a write takes long the log is open, and a reader that is late does not undo
// what a faster one stored.
func TestReadLogs_ASlowWrite(t *testing.T) {
	r := newLogging(t)
	began, goOn := make(chan struct{}), make(chan struct{})
	first := true
	r.write = func() error {
		if first {
			first = false
			close(began)
			<-goOn
		}
		return nil
	}
	r.call("comment_task", map[string]any{"task_key": "DEMO-2"}, `{}`, false)
	slow := make(chan error, 1)
	go func() { slow <- r.read() }()
	<-began
	assert.True(t, r.log().Open)
	assert.False(t, r.log().ChangedNothing())

	r.call("comment_task", map[string]any{"task_key": "DEMO-3"}, `{}`, false)
	r.exit()
	close(goOn)
	require.NoError(t, <-slow)
	require.Len(t, r.written, 2)
	assert.True(t, r.written[0].Known(), "the faster one, while the slow one waited")
	assert.Equal(t, 2, r.written[0].StepCount)
	assert.True(t, r.written[1].Open, "the late one is open, which storage does not write over a closed one")
}

// The end of a run does what else it does also when its log cannot be read.
func TestRunEnded_ALogThatFails(t *testing.T) {
	r := newLogging(t)
	r.write = func() error { return errors.New("the database is down") }
	r.call("comment_task", map[string]any{"task_key": "DEMO-2"}, `{}`, false)
	_, ours, err := r.svc.RunEnded(r.ctx, r.run.RunID)
	require.NoError(t, err)
	assert.True(t, ours)
}

// A log from before the tasks were kept beside the reasons is judged by the reasons.
func TestReadLogs_MissedOfAnOldLog(t *testing.T) {
	r := newLogging(t)
	r.run.Log.Asks, r.run.Log.Woke = nil, []model.Reason{{Kind: model.EventNobody, TaskKey: "DEMO-8"}}
	r.exit()
	assert.Equal(t, []string{"DEMO-8"}, r.log().Missed)
}

// The tasks that a run passed over are stored when the run is over, not before: it can
// still get to them.
func TestReadLogs_WhatARunMissed(t *testing.T) {
	r := newLogging(t)
	r.run.Log.Asks, r.run.Log.Ready, r.run.Log.FreeSessions = []string{"DEMO-7", "DEMO-8", "DEMO-9"}, []string{"DEMO-10"}, []string{"s1"}
	r.call("assign_task", map[string]any{"task_key": "DEMO-8", "session_id": "s1"}, `{}`, false)
	r.call("wal_append", map[string]any{"project_key": "DEMO", "title": "tick", "body": "DEMO-9: waits for the deploy"}, `{}`, false)
	require.NoError(t, r.read())
	assert.Empty(t, r.log().Missed)
	r.exit()
	require.True(t, r.log().Known())
	assert.Equal(t, []string{"DEMO-7"}, r.log().Missed)
}

// The answer names the session by its name; the free ones are kept by their ids.
func TestReadLogs_AFreeSessionWasLeft(t *testing.T) {
	for free, want := range map[string][]string{"s1": nil, "s2": {"DEMO-10"}} {
		r := newLogging(t)
		r.run.Log.Asks, r.run.Log.Ready, r.run.Log.FreeSessions = []string{}, []string{"DEMO-10"}, []string{free}
		r.call("assign_task", map[string]any{"task_key": "DEMO-8", "session_id": "s1"}, `{"task_key":"DEMO-8","assignment":{"session_id":"s1","session_name":"builder"}}`, false)
		r.call("start_run", map[string]any{"task_key": "DEMO-9"}, `{}`, false)
		r.exit()
		assert.Equal(t, want, r.log().Missed, free)
	}
}
