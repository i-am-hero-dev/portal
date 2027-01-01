package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// fakeHolds answers what the task says: who holds it, who has an open question.
type fakeHolds map[bson.ObjectID]taskmodel.Hold

func (f fakeHolds) TaskHolds(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]taskmodel.Hold, error) {
	out := map[bson.ObjectID]taskmodel.Hold{}
	for _, id := range ids {
		if h, ok := f[id]; ok {
			out[id] = h
		}
	}
	return out, nil
}

type fakeHoldsAt struct{ fakeHolds }

func (f fakeHoldsAt) TaskHolds(ctx context.Context, _ string, ids []bson.ObjectID) (map[bson.ObjectID]taskmodel.Hold, error) {
	return f.fakeHolds.TaskHolds(ctx, ids)
}

func listWith(t *testing.T, holds fakeHolds, rows ...model.Session) []model.SessionRow {
	t.Helper()
	l, err := NewSessionList(listStore{rows: rows}, func() time.Time { return t0 })
	require.NoError(t, err)
	out, err := l.WithHolds(holds).ListSessions(context.Background())
	require.NoError(t, err)
	return out
}

// A row bound to a task whose claim expired or moved to another session is
// not "probably stuck": it holds nothing.
func TestSessionList_StuckNeedsTheClaimToBeTheSessions(t *testing.T) {
	own, lapsed, taken := holder(20*time.Minute), holder(20*time.Minute), holder(20*time.Minute)
	own.SessionID, lapsed.SessionID, taken.SessionID = "own", "lapsed", "taken"
	rows := listWith(t, fakeHolds{
		*own.TaskID:    {ClaimActor: "tok#own"},
		*lapsed.TaskID: {}, // the task exists, its claim has expired
		*taken.TaskID:  {ClaimActor: "tok#other"},
	}, own, lapsed, taken)
	assert.Equal(t, model.EstimateStuck, rows[0].Estimate)
	assert.Equal(t, model.EstimateIdle, rows[1].Estimate, "claim expired")
	assert.Equal(t, model.EstimateIdle, rows[2].Estimate, "another session holds it now")
}

// A question to the owner is stored on the task when ask_owner succeeds. The
// hook event for it can be throttled away, so the last hook seen is some other
// tool: the stored question still makes the session "waiting for you".
func TestSessionList_StoredQuestionWinsOverAThrottledHook(t *testing.T) {
	s := holder(40 * time.Minute) // last hook seen: Bash, 40 minutes ago
	rows := listWith(t, fakeHolds{*s.TaskID: {ClaimActor: "tok#s1", QuestionSessions: []string{"s1"}}}, s)
	assert.Equal(t, model.EstimateWaiting, rows[0].Estimate)
}

// A failed ask_owner stores no question: its hook event alone (the tool name
// as the last event) is not "waiting", and the silence is still a stall.
func TestSessionList_FailedAskOwnerIsNotWaiting(t *testing.T) {
	s := holder(40 * time.Minute)
	s.LastTool = "mcp__plugin_iamhero_iamhero__ask_owner"
	rows := listWith(t, fakeHolds{*s.TaskID: {ClaimActor: "tok#s1"}}, s)
	assert.Equal(t, model.EstimateStuck, rows[0].Estimate)
}

// An open question outlives the turn: after Stop the session still waits for
// the owner, not "idle". Another session's question, or an answered one (not
// listed), does not make this one wait; an unnamed question counts for the
// claim holder.
func TestSessionList_OpenQuestionAndStop(t *testing.T) {
	ended := holder(5 * time.Minute)
	at := t0
	ended.EndedAt = &at
	other := holder(40 * time.Minute)
	other.SessionID = "s2"
	unnamed := holder(40 * time.Minute)
	unnamed.SessionID = "s3"
	rows := listWith(t, fakeHolds{
		*ended.TaskID:   {ClaimActor: "tok#s1", QuestionSessions: []string{"s1"}},
		*other.TaskID:   {ClaimActor: "tok#s2", QuestionSessions: []string{"s9"}},
		*unnamed.TaskID: {ClaimActor: "tok#s3", QuestionSessions: []string{""}},
	}, ended, other, unnamed)
	assert.Equal(t, model.EstimateWaiting, rows[0].Estimate, "asked, then the turn ended")
	assert.Equal(t, model.EstimateStuck, rows[1].Estimate, "somebody else's question")
	assert.Equal(t, model.EstimateWaiting, rows[2].Estimate, "unnamed question of the claim holder")
}

func newHoldWatchdog(t *testing.T, st *fakeStalls, push *recordingPush, h fakeHolds) *Watchdog {
	t.Helper()
	wd, err := NewWatchdog(WatchdogConfig{
		Stalls: st, Thresholds: fixedLimits(15 * time.Minute), Owners: fakeOwners{}, Push: push, Log: zap.NewNop(),
		Holds: fakeHoldsAt{h}, Now: func() time.Time { return t0 },
	})
	require.NoError(t, err)
	return wd
}

// The watchdog opens no episode (and so sends no push) for a stale binding.
func TestWatchdog_StaleBindingOpensNoEpisode(t *testing.T) {
	stale := holder(20 * time.Minute)
	push := &recordingPush{devices: 1}
	wd := newHoldWatchdog(t, &fakeStalls{sessions: []model.Session{stale}}, push, fakeHolds{*stale.TaskID: {ClaimActor: "tok#someone-else"}})
	res, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Zero(t, res.Opened)
	assert.Empty(t, push.sent)
}

// A successful ask_owner whose hook event was throttled sends no stuck push;
// a failed one (nothing stored) does.
func TestWatchdog_StoredQuestionIsNotStuckButAFailedAskIs(t *testing.T) {
	asked, failed := holder(30*time.Minute), holder(30*time.Minute)
	failed.SessionID = "s2"
	failed.LastTool = "mcp__plugin_iamhero_iamhero__ask_owner"
	push := &recordingPush{devices: 1}
	st := &fakeStalls{sessions: []model.Session{asked, failed}}
	wd := newHoldWatchdog(t, st, push, fakeHolds{
		*asked.TaskID:  {ClaimActor: "tok#s1", QuestionSessions: []string{"s1"}},
		*failed.TaskID: {ClaimActor: "tok#s2"},
	})
	res, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, res.Opened)
	require.Len(t, st.open(), 1)
	assert.Equal(t, "s2", st.open()[0].SessionID)
}
