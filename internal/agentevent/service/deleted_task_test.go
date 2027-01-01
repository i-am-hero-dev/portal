package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// claimedTask is the task of holder's session s1, with a claim that still runs.
func claimedTask(s *model.Session) *taskmodel.Task {
	return &taskmodel.Task{ID: *s.TaskID, Key: s.TaskKey, Claim: &taskmodel.Claim{
		ActorID: "tok#s1", ActorType: "agent", ClaimedAt: t0.Add(-time.Hour), ExpiresAt: t0.Add(time.Hour)}}
}

// The claim of a deleted task still runs, but nobody is stuck on it.
func TestWatchdog_DeletedTaskIsNotPushed(t *testing.T) {
	for name, deleted := range map[string]bool{"kept": false, "deleted": true} {
		s := holder(20 * time.Minute)
		tk := claimedTask(&s)
		if deleted {
			tk.DeletedAt = &t0
		}
		holds := fakeHolds{tk.ID: taskmodel.NewHold(tk, t0)}
		push := &recordingPush{devices: 1}
		res, err := newHoldWatchdog(t, &fakeStalls{sessions: []model.Session{s}}, push, holds).Sweep(context.Background())
		require.NoError(t, err, name)
		if !deleted {
			assert.Equal(t, 1, res.Opened, name)
			assert.Len(t, push.sent, 1, name)
			continue
		}
		assert.Zero(t, res.Opened, name)
		assert.Empty(t, push.sent, name)
		assert.Equal(t, model.EstimateIdle, listWith(t, holds, s)[0].Estimate, "the Sessions page says the same")
	}
}

// A task deleted between the check and the push: the episode is closed unsent.
func TestWatchdog_TaskDeletedBeforeThePush(t *testing.T) {
	s := holder(20 * time.Minute)
	tk := claimedTask(&s)
	holds := fakeHolds{tk.ID: taskmodel.NewHold(tk, t0)}
	st := &fakeStalls{sessions: []model.Session{s}}
	st.afterClaim = func() {
		tk.DeletedAt = &t0
		holds[tk.ID] = taskmodel.NewHold(tk, t0)
	}
	push := &recordingPush{devices: 1}
	_, err := newHoldWatchdog(t, st, push, holds).Sweep(context.Background())
	require.NoError(t, err)
	assert.Empty(t, push.sent)
	require.Len(t, st.stalls, 1)
	assert.NotNil(t, st.stalls[0].ClosedAt)
}
