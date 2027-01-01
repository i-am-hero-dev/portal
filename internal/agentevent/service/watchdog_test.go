package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// holder is a session that holds DEMO-1 with an open turn, last heard of
// `silent` before t0.
func holder(silent time.Duration) model.Session {
	id := bson.NewObjectID()
	return model.Session{
		TenantID: "acme", SessionID: "s1", TaskID: &id, TaskKey: "DEMO-1",
		LastEventAt: t0.Add(-silent), LastHook: model.HookPostToolUse, LastTool: "Bash",
	}
}

// A silent session holding a task with an open turn is probably stuck, and
// running the watchdog twice leaves exactly one episode and one push.
func TestWatchdog_S1_SilentHolderIsStuckOnce(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 1}
	wd := newTestWatchdog(t, st, push, &now)

	s := st.sessions[0]
	assert.Equal(t, model.EstimateStuck, model.EstimateOf(&s, now, 15*time.Minute))
	assert.Equal(t, "probably stuck", model.EstimateStuck.Label())

	first, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	second, err := wd.Sweep(context.Background())
	require.NoError(t, err)

	assert.Equal(t, 1, first.Opened)
	assert.Equal(t, 0, second.Opened)
	assert.Len(t, st.open(), 1)
	assert.Len(t, push.sent, 1, "one notification per episode")
}

// In a shared tenant the notice goes to the person whose session it is.
func TestWatchdog_TellsTheSessionsOwner(t *testing.T) {
	now := t0
	s := holder(20 * time.Minute)
	s.OwnerID = "alice"
	push := &recordingPush{devices: 1}
	_, err := newTestWatchdog(t, &fakeStalls{sessions: []model.Session{s}}, push, &now).Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "alice", push.to)
}

// A session whose last event is a Notification hook is waiting for
// them, however long it has been, and no stuck notice is sent.
func TestWatchdog_S2_WaitingOnOwnerIsNotStuck(t *testing.T) {
	for name, mutate := range map[string]func(*model.Session){
		"notification": func(s *model.Session) { s.LastHook = model.HookNotification },
	} {
		t.Run(name, func(t *testing.T) {
			now := t0
			s := holder(10 * time.Minute)
			mutate(&s)
			st := &fakeStalls{sessions: []model.Session{s}}
			push := &recordingPush{devices: 1}
			wd := newTestWatchdog(t, st, push, &now)

			now = t0.Add(3 * time.Hour) // N minutes pass, and then some
			res, err := wd.Sweep(context.Background())
			require.NoError(t, err)

			assert.Equal(t, model.EstimateWaiting, model.EstimateOf(&s, now, 15*time.Minute))
			assert.Contains(t, model.EstimateWaiting.Label(), "waiting for you")
			assert.Equal(t, 0, res.Opened)
			assert.Empty(t, push.sent)
		})
	}
}

// The next event closes the episode; a later stall is a new episode with its
// own notification.
func TestWatchdog_NextEventClosesEpisode(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 1}
	wd := newTestWatchdog(t, st, push, &now)
	_, err := wd.Sweep(context.Background())
	require.NoError(t, err)

	st.sessions[0].LastEventAt = now.Add(-time.Minute) // the agent spoke
	res, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, res.Closed)
	assert.Empty(t, st.open())

	now = now.Add(30 * time.Minute) // silent again
	res, err = wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, res.Opened)
	assert.Len(t, push.sent, 2)
}

// A failed push is retried by the next run, and still counts once.
func TestWatchdog_FailedPushRetriesOnce(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 1, fail: true}
	wd := newTestWatchdog(t, st, push, &now)
	_, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Empty(t, push.sent)

	push.fail = false
	for range 2 {
		now = now.Add(time.Hour)
		_, err = wd.Sweep(context.Background())
		require.NoError(t, err)
	}
	assert.Len(t, push.sent, 1)
}

func TestEstimateOf_States(t *testing.T) {
	ended := t0
	cases := map[string]struct {
		mutate func(*model.Session)
		silent time.Duration
		want   model.Estimate
	}{
		"fresh":            {func(*model.Session) {}, time.Minute, model.EstimateActive},
		"turn ended":       {func(s *model.Session) { s.EndedAt = &ended }, time.Hour, model.EstimateIdle},
		"session ended":    {func(s *model.Session) { s.Closed = true }, time.Hour, model.EstimateOffline},
		"no task, silent":  {func(s *model.Session) { s.TaskID = nil }, time.Hour, model.EstimateIdle},
		"no task, fresh":   {func(s *model.Session) { s.TaskID = nil }, time.Minute, model.EstimateActive},
		"question later":   {func(s *model.Session) { s.LastHook = model.HookNotification }, 5 * time.Hour, model.EstimateWaiting},
		"silent holder":    {func(*model.Session) {}, 16 * time.Minute, model.EstimateStuck},
		"just under limit": {func(*model.Session) {}, 14 * time.Minute, model.EstimateActive},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := holder(c.silent)
			c.mutate(&s)
			assert.Equal(t, c.want, model.EstimateOf(&s, t0, 15*time.Minute))
		})
	}
}

func TestStuckAfterFor_Bounds(t *testing.T) {
	assert.Equal(t, 15*time.Minute, model.StuckAfterFor(0))
	assert.Equal(t, 5*time.Minute, model.StuckAfterFor(5))
	assert.Equal(t, 15*time.Minute, model.StuckAfterFor(3))
	assert.Equal(t, 15*time.Minute, model.StuckAfterFor(999))
	assert.Equal(t, "DEMO", model.ProjectKeyOf("DEMO-12"))
}

func TestWatchdogHostedOutageStillPushesMCP(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 1}
	wd := newTestWatchdog(t, st, push, &now)
	_, err := st.OpenStall(t.Context(), &model.Stall{ID: bson.NewObjectID(), RunID: bson.NewObjectID(), SessionID: "hosted", TenantID: "acme", DetectedAt: now.Add(-time.Hour)})
	require.NoError(t, err)
	wd.cfg.Hosted = func(context.Context, time.Time, *model.Stall) ([]model.Stall, error) {
		return nil, context.DeadlineExceeded
	}
	res, err := wd.Sweep(t.Context())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, res.Notified)
	require.Len(t, push.sent, 1)
	require.Contains(t, push.sent[0].Title, "probably stuck")
}
