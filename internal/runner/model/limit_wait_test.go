package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/pkg/utc"
)

func TestLimitLabel(t *testing.T) {
	at := time.Date(2026, 5, 4, 20, 0, 0, 0, time.UTC)
	r := &Run{State: RunRunning, Limit: &LimitWait{At: at, Until: at.Add(90 * time.Minute)}}
	assert.Equal(t, "waiting for the limit reset at 21:30 UTC", r.LimitLabel())
	r.Limit.Until = at.Add(5 * time.Hour)
	assert.Equal(t, "waiting for the limit reset at 05 May 01:00 UTC", r.LimitLabel())

	r.CancelRequested = true
	assert.Empty(t, r.LimitLabel())
	r.CancelRequested, r.Limit.EndedAt = false, &at
	assert.Empty(t, r.LimitLabel())
	assert.False(t, r.EndedAtLimit())

	r.Limit.EndedAt, r.State = nil, RunCleaned
	assert.Empty(t, r.LimitLabel())
	assert.True(t, r.EndedAtLimit())
	assert.Empty(t, (&Run{State: RunRunning}).LimitLabel())
}

// The hour of a tick stands still during the wait and begins anew after it.
func TestOverdue_AUsageLimitIsNotTheOrchestratorsTime(t *testing.T) {
	at := time.Date(2026, 5, 4, 20, 0, 0, 0, time.UTC)
	r := &Run{State: RunRunning, CreatedAt: at, Limit: &LimitWait{At: at.Add(time.Minute), Until: at.Add(5 * time.Hour)}}
	r.Orchestrator = &OrchestratorJob{Tick: &Tick{ID: bson.NewObjectID(), At: at, TakenAt: &at}}
	assert.False(t, r.Overdue(at.Add(4*time.Hour)))
	ended := at.Add(5 * time.Hour)
	r.Limit.EndedAt = &ended
	assert.False(t, r.Overdue(ended.Add(59*time.Minute)))
	assert.True(t, r.Overdue(ended.Add(61*time.Minute)))
}

func TestHeldAtLimit(t *testing.T) {
	now := utc.Now()
	r := &Run{State: RunQueued, CreatedAt: now, LoginQueue: LoginQueue{Held: &LimitWait{At: now, Until: now.Add(time.Hour)}}}
	assert.Equal(t, "waiting for the limit reset at "+r.Held.Clock(), r.LimitLabel())
	assert.Equal(t, r.Held.Until, r.QueuedSince())
	r.Held.Until = now.Add(-time.Minute)
	assert.Empty(t, r.LimitLabel())
	assert.Equal(t, now, r.QueuedSince(), "never before it was queued")

	for _, c := range []struct {
		r    Run
		want bool
	}{
		{Run{Mode: ModeAuto}, false}, {Run{Mode: ModeAuto, Scheduled: true}, true}, {Run{Mode: ModeHandsOn, Scheduled: true}, false},
		{Run{Mode: ModeAuto, LoginQueue: LoginQueue{ByAgent: true}}, true},
	} {
		assert.Equal(t, c.want, c.r.DefersAtLimit())
	}
}
