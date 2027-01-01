package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// pendingEpisode opens an episode for a stuck holder whose push reached no
// device, so it stays pending with the session on a machine called "laptop".
type pendingEpisode struct {
	wd    *Watchdog
	st    *fakeStalls
	push  *recordingPush
	holds fakeHolds
	seen  fakeSeenAt
	sess  model.Session
	now   time.Time
}

func newPending(t *testing.T) *pendingEpisode {
	t.Helper()
	p := &pendingEpisode{sess: holder(20 * time.Minute), push: &recordingPush{}, now: t0}
	p.sess.Machine = "laptop"
	p.st = &fakeStalls{sessions: []model.Session{p.sess}}
	p.holds = fakeHolds{*p.sess.TaskID: {ClaimActor: "tok#s1"}}
	p.seen = fakeSeenAt{"acme": {"laptop": t0.Add(-time.Minute)}}
	wd, err := NewWatchdog(WatchdogConfig{
		Stalls: p.st, Thresholds: fixedLimits(15 * time.Minute), Owners: fakeOwners{}, Push: p.push, Log: zap.NewNop(),
		Holds: fakeHoldsAt{p.holds}, Machines: p.seen, Now: func() time.Time { return p.now },
	})
	require.NoError(t, err)
	p.wd = wd
	_, err = wd.Sweep(context.Background())
	require.NoError(t, err)
	require.Len(t, p.st.open(), 1, "the episode is open and pending")
	require.Equal(t, 1, p.push.calls, "one attempt reached nobody")
	p.now = p.now.Add(model.RetryBase) // its backoff has passed
	return p
}

// Before every push attempt, retries included, the episode is checked again
// against the state now: one that no longer qualifies is closed with the
// reason and not pushed, even if the state changed after the sweep's own
// closing step (notifyPending is called on its own here).
func TestWatchdog_RetryRechecksTheStateBeforePushing(t *testing.T) {
	cases := map[string]struct {
		change func(*pendingEpisode)
		why    string
	}{
		"claim taken by another session": {func(p *pendingEpisode) { p.holds[*p.sess.TaskID] = taskmodel.Hold{ClaimActor: "tok#s2"} }, whyNoClaim},
		"claim lapsed":                   {func(p *pendingEpisode) { p.holds[*p.sess.TaskID] = taskmodel.Hold{} }, whyNoClaim},
		"asked the owner": {func(p *pendingEpisode) {
			p.holds[*p.sess.TaskID] = taskmodel.Hold{ClaimActor: "tok#s1", QuestionSessions: []string{"s1"}}
		}, whyWaiting},
		"machine gone":        {func(p *pendingEpisode) { p.seen["acme"]["laptop"] = t0.Add(-time.Hour) }, whyGone},
		"session spoke again": {func(p *pendingEpisode) { p.st.sessions[0].LastEventAt = t0 }, whyOver},
		"session ended":       {func(p *pendingEpisode) { p.st.sessions[0].Closed = true }, whyOver},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPending(t)
			c.change(p)
			p.push.devices = 1 // a device appeared: the push would now go out
			p.now = p.now.Add(time.Minute)
			sent, err := p.wd.notifyPending(context.Background(), p.now)
			require.NoError(t, err)
			assert.Zero(t, sent)
			assert.Empty(t, p.push.sent, "no push for an episode that no longer qualifies")
			assert.Empty(t, p.st.open())
			assert.Equal(t, c.why, p.st.stalls[0].ClosedWhy)
		})
	}
}

// The state is unchanged: the retry still goes out, once.
func TestWatchdog_RetryStillPushesWhenTheEpisodeQualifies(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	for range 3 {
		p.now = p.now.Add(time.Minute)
		_, err := p.wd.Sweep(context.Background())
		require.NoError(t, err)
	}
	assert.Len(t, p.push.sent, 1)
	assert.Empty(t, p.st.stalls[0].ClosedWhy)
}

// Open episodes that were already sent never fill the retry limit: 500+ of
// them and one old pending episode, and the pending one is still pushed.
func TestWatchdog_SentEpisodesDoNotStarveThePendingOne(t *testing.T) {
	p := newPending(t)
	old := p.st.stalls[0] // detected first, still pending
	for i := 0; i < maxOpen+20; i++ {
		sentAt := p.now
		p.st.stalls = append(p.st.stalls, &model.Stall{
			ID: bson.NewObjectID(), TenantID: "acme", SessionID: fmt.Sprintf("other-%d", i), TaskID: bson.NewObjectID(),
			LastEventAt: t0, DetectedAt: p.now.Add(time.Hour), Notify: model.NotifySent, NotifyAt: &sentAt,
		})
	}
	p.push.devices = 1
	p.now = p.now.Add(time.Minute)
	got, err := p.st.PendingStalls(context.Background(), p.now, model.NotifyLease, maxOpen)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, old.ID, got[0].ID)
	sent, err := p.wd.notifyPending(context.Background(), p.now)
	require.NoError(t, err)
	assert.Equal(t, 1, sent)
}

// A full batch of old episodes that never reach a device must not starve a
// newer one: each failure backs the episode off, so the next sweep reaches the
// newer episode.
func TestWatchdog_FailingOldEpisodesDoNotStarveANewOne(t *testing.T) {
	p := newPending(t)
	add := func(id string, detected time.Time) *model.Stall {
		sess := p.sess
		sess.SessionID = id
		task := bson.NewObjectID()
		sess.TaskID = &task
		p.st.sessions = append(p.st.sessions, sess)
		p.holds[task] = taskmodel.Hold{ClaimActor: "tok#" + id}
		st := &model.Stall{ID: bson.NewObjectID(), TenantID: sess.TenantID, SessionID: id, TaskID: task, LastEventAt: sess.LastEventAt, DetectedAt: detected}
		p.st.stalls = append(p.st.stalls, st)
		return st
	}
	for i := 0; i < maxOpen; i++ {
		add(fmt.Sprintf("old-%d", i), p.now.Add(-time.Hour))
	}
	fresh := add("fresh", p.now)

	p.now = p.now.Add(time.Minute)
	_, err := p.wd.notifyPending(context.Background(), p.now)
	require.NoError(t, err)
	assert.NotNil(t, p.st.stalls[1].NextTryAt, "a failed old episode is backed off")
	assert.Equal(t, 1, p.st.stalls[1].Attempts)

	callsBefore := p.push.calls
	p.push.devices = 1
	p.now = p.now.Add(time.Minute)
	_, err = p.wd.notifyPending(context.Background(), p.now)
	require.NoError(t, err)
	assert.Equal(t, model.NotifySent, fresh.Notify, "the newer episode was attempted and delivered")
	assert.Greater(t, p.push.calls, callsBefore)
}

func TestRetryDelay_DoublesAndCaps(t *testing.T) {
	assert.Equal(t, time.Minute, model.RetryDelay(1))
	assert.Equal(t, 2*time.Minute, model.RetryDelay(2))
	assert.Equal(t, 8*time.Minute, model.RetryDelay(4))
	assert.Equal(t, time.Hour, model.RetryDelay(20))
}
