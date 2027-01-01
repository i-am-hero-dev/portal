package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

var t0 = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func session(age time.Duration) model.Session {
	id := bson.NewObjectID()
	return model.Session{TaskID: &id, LastEventAt: t0.Add(-age), LastTool: "Bash", Machine: "mac"}
}

func TestSessionState_Boundaries(t *testing.T) {
	stopped := session(time.Minute)
	stoppedAt := t0
	stopped.EndedAt = &stoppedAt
	closed := stopped
	closed.Closed = true

	tests := []struct {
		name string
		s    model.Session
		want model.LivenessState
	}{
		{"just now", session(0), model.LivenessActive},
		{"14m59s", session(15*time.Minute - time.Second), model.LivenessActive},
		{"exactly 15m is paused", session(15 * time.Minute), model.LivenessPaused},
		{"59m59s", session(60*time.Minute - time.Second), model.LivenessPaused},
		{"exactly 60m is idle", session(60 * time.Minute), model.LivenessIdle},
		{"3h", session(3 * time.Hour), model.LivenessIdle},
		{"Stop after a fresh event is paused (turn ended, waiting)", stopped, model.LivenessPaused},
		{"SessionEnd is idle at once", closed, model.LivenessIdle},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, model.SessionState(&tc.s, t0))
		})
	}
}

func TestComputeLiveness_NoSessions(t *testing.T) {
	_, ok := model.ComputeLiveness(nil, t0)
	assert.False(t, ok, "never bound: nothing to show")
}

func TestComputeLiveness_SeveralSessions(t *testing.T) {
	old, fresh, mid := session(3*time.Hour), session(2*time.Minute), session(30*time.Minute)
	fresh.LastTool, fresh.Machine = "Edit", "studio"

	l, ok := model.ComputeLiveness([]model.Session{old, fresh, mid}, t0)
	require.True(t, ok)
	assert.Equal(t, model.LivenessActive, l.State)
	assert.Equal(t, 3, l.Sessions)
	assert.Equal(t, fresh.LastEventAt, l.LastEventAt)
	assert.Equal(t, "Edit", l.LastTool)
	assert.Equal(t, "studio", l.Machine)
}

// A session that just stopped has the newest event but must not hide
// another session that is still working.
func TestComputeLiveness_StoppedNewestDoesNotHideActive(t *testing.T) {
	working := session(10 * time.Minute)
	stopped := session(time.Minute)
	end := t0
	stopped.EndedAt = &end
	stopped.LastTool = "Stop-tool"

	l, ok := model.ComputeLiveness([]model.Session{stopped, working}, t0)
	require.True(t, ok)
	assert.Equal(t, model.LivenessActive, l.State)
	assert.Equal(t, working.LastEventAt, l.LastEventAt)
	assert.Equal(t, "Bash", l.LastTool)
}

func TestComputeLiveness_OnlyStopped(t *testing.T) {
	s := session(time.Minute)
	end := t0
	s.EndedAt = &end
	l, ok := model.ComputeLiveness([]model.Session{s}, t0)
	require.True(t, ok)
	assert.Equal(t, model.LivenessPaused, l.State, "a Stop is the end of a turn, not of the session")

	old := session(2 * time.Hour)
	old.EndedAt = &end
	l, ok = model.ComputeLiveness([]model.Session{old}, t0)
	require.True(t, ok)
	assert.Equal(t, model.LivenessIdle, l.State, "an hour of silence after a Stop is idle")
}

func TestShortTool(t *testing.T) {
	assert.Equal(t, "claim_task", model.ShortTool("mcp__iamhero__claim_task"))
	assert.Equal(t, "Bash", model.ShortTool("Bash"))
	assert.Equal(t, "", model.ShortTool(""))
	assert.Equal(t, "mcp__broken", model.ShortTool("mcp__broken"))
	assert.Equal(t, "<img src=x onerror=alert(1)>", model.ShortTool("mcp__x__<img src=x onerror=alert(1)>"))
}

// NoChannel follows the session the liveness describes: the task's agent
// will not get comments when that session has no live channel.
func TestComputeLiveness_NoChannel(t *testing.T) {
	seen := t0.Add(-5 * time.Second)
	withChannel, without := session(2*time.Minute), session(3*time.Minute)
	withChannel.ChannelSeenAt = &seen

	l, ok := model.ComputeLiveness([]model.Session{without, withChannel}, t0)
	require.True(t, ok)
	assert.False(t, l.NoChannel, "the described session (newest active) has a live channel")

	l, ok = model.ComputeLiveness([]model.Session{without}, t0)
	require.True(t, ok)
	assert.True(t, l.NoChannel)
}

// An open session names its problem only while its runner still repeats it.
func TestSession_Undeliverable(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	s := model.Session{DeliveryProblem: "does not open", LastEventAt: now.Add(-time.Minute), ChannelSeenAt: &now}
	assert.Equal(t, "does not open", s.Undeliverable(now))
	assert.False(t, s.HasLiveChannel(now))
	assert.Empty(t, s.Undeliverable(now.Add(3*time.Minute)), "the runner is silent")
	s.Closed = true
	assert.Empty(t, s.Undeliverable(now))
}

// A busy computer keeps its runner silent for minutes while its sessions work:
// they stay reachable. A closed session is not, however lately it was listed.
func TestSession_HasLiveChannel(t *testing.T) {
	now := time.Date(2026, 12, 24, 13, 25, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, tc := range map[string]struct {
		s    model.Session
		want bool
	}{
		"one late round":                    {model.Session{ChannelSeenAt: ago(45 * time.Second)}, true},
		"minutes of silence, idle session":  {model.Session{ChannelSeenAt: ago(6 * time.Minute), LastEventAt: now.Add(-time.Hour)}, false},
		"minutes of silence, it works":      {model.Session{ChannelSeenAt: ago(11 * time.Minute), LastEventAt: now.Add(-time.Minute)}, true},
		"the runner is gone, it works":      {model.Session{ChannelSeenAt: ago(31 * time.Minute), LastEventAt: now}, false},
		"never had a channel":               {model.Session{LastEventAt: now}, false},
		"closed a moment after the listing": {model.Session{ChannelSeenAt: ago(time.Second), LastEventAt: now, Closed: true}, false},
	} {
		assert.Equal(t, tc.want, tc.s.HasLiveChannel(now), name)
	}
}
