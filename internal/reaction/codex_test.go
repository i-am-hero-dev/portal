package reaction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/mocks"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func (d *desk) Pick(context.Context, *Record) (string, error) {
	for _, s := range d.open {
		if d.lost[s] == "" {
			return s, nil
		}
	}
	var later *NotNow
	if errors.As(d.noStart, &later) {
		return "", later
	}
	return "", nil
}

func (d *desk) Drop(context.Context, *Record, *Attempt) error { return nil }

func (d *desk) Ask(_ context.Context, _ *Record, a *Attempt, text string) (string, error) {
	if !d.asked[a.RunID] {
		d.asked[a.RunID] = true
		d.asks = append(d.asks, text)
	}
	if d.paused {
		return "", ErrPaused
	}
	return d.lost[a.Session], nil
}

func (d *desk) Request(_ context.Context, taskKey, text string) error {
	d.room = append(d.room, taskKey+": "+text)
	return nil
}

func codexDesk(holds string, open ...string) *desk {
	d := newDesk(holds)
	d.r.Review, d.open = tasktier.ReviewCodex, open
	d.lost, d.asked = map[string]string{}, map[bson.ObjectID]bool{}
	return d
}

func TestCodex_NobodyOnlineWaitsADayThenOneNotice(t *testing.T) {
	for _, holds := range []string{tasktier.HoldsNone, tasktier.HoldsBoth} {
		d := codexDesk(holds)
		took := d.play(t, map[time.Duration]func(){
			23 * time.Hour: func() { assert.Equal(t, StateRequested, d.r.State) },
		})
		assert.Equal(t, CodexTime, took)
		assert.Equal(t, StateExpired, d.r.State)
		assert.Equal(t, []string{"alice: DEMO-1: no Codex session could be asked within 24 hours"}, d.told)
		assert.Len(t, d.comments, 1)
		assert.Empty(t, d.asks)
		assert.Empty(t, d.moves)

		d.play(t, nil) // the hand-over is planned again
		assert.Len(t, d.told, 1)
	}
}

func TestCodex_BackMovesTheTaskOnlyWhenItHolds(t *testing.T) {
	for holds, moves := range map[string][]string{tasktier.HoldsNone: nil, tasktier.HoldsClose: {taskmodel.StatusInProgress}} {
		d := codexDesk(holds, "codex-one")
		took := d.play(t, map[time.Duration]func(){time.Hour: func() { d.settle(taskmodel.ReviewBack) }})
		assert.Equal(t, moves, d.moves, holds)
		assert.Equal(t, time.Hour, took, "the verdict wakes it")
		assert.Empty(t, d.reviews, "the session posted its review itself")
		assert.Empty(t, d.told)
		require.Len(t, d.asks, 1, "asked once, however often it is looked at")
		assert.Contains(t, d.asks[0], d.r.Attempts[0].RunID.Hex())
		assert.Contains(t, d.asks[0], `"session_id":"codex-one"`)
		assert.Len(t, d.room, 1)
		assert.Empty(t, d.started, "no run is started")
	}
}

func TestCodex_ASessionThatOpensLaterIsAsked(t *testing.T) {
	d := codexDesk(tasktier.HoldsBoth)
	d.play(t, map[time.Duration]func(){
		3 * time.Hour: func() { d.open = []string{"codex-late"} },
		4 * time.Hour: func() { d.settle(taskmodel.ReviewOK) },
	})
	require.Len(t, d.r.Attempts, 1)
	assert.Equal(t, "codex-late", d.r.Attempts[0].Session)
	assert.True(t, d.r.Attempts[0].KeepsRequest)
	assert.Empty(t, d.moves)
}

func TestCodex_AClosedSessionIsReplaced(t *testing.T) {
	d := codexDesk(tasktier.HoldsBoth, "codex-one", "codex-two")
	d.play(t, map[time.Duration]func(){
		time.Hour:     func() { d.lost["codex-one"] = "it was closed before it gave a verdict" },
		2 * time.Hour: func() { d.settle(taskmodel.ReviewOK) },
	})
	require.Len(t, d.r.Attempts, 2)
	assert.Equal(t, "it was closed before it gave a verdict", d.r.Attempts[0].Problem)
	assert.Equal(t, "codex-two", d.r.Attempts[1].Session)
	assert.Len(t, d.asks, 2)
}

func TestCodex_ANewerCommitEndsTheRequest(t *testing.T) {
	d := codexDesk(tasktier.HoldsBoth, "codex-one")
	d.play(t, map[time.Duration]func(){time.Hour: func() { d.r.Stale = true }})
	assert.NotEmpty(t, d.r.Attempts[0].Problem)
	assert.Empty(t, d.comments)
	assert.Empty(t, d.told)
}

// Another commit replaced this one between the last look and the end.
func TestCodex_AReplacedRecordDoesNotExpire(t *testing.T) {
	d := codexDesk(tasktier.HoldsNone)
	d.r.Stale = true
	_, err := (&Codex{Records: d}).Expire(t.Context(), d.r.ID)
	require.NoError(t, err)
	assert.Equal(t, StateRequested, d.r.State)
}

// The message is recognised by its text when a step is repeated.
func TestAskText_DoesNotChangeWithTheHold(t *testing.T) {
	r, a := codexDesk(tasktier.HoldsNone).r, &Attempt{RunID: bson.NewObjectID(), Session: "codex-one"}
	text := askText(&r, a)
	r.Holds = tasktier.HoldsBoth
	assert.Equal(t, text, askText(&r, a))
}

func TestLaunch_StartsTheWorkflowOfTheKind(t *testing.T) {
	for review, name := range map[string]string{tasktier.ReviewCodex: CodexWorkflowName, tasktier.ReviewCheck: WorkflowName, tasktier.ReviewSecurity: WorkflowName} {
		tc := &mocks.Client{}
		tc.On("SignalWithStartWorkflow", mock.Anything, mock.Anything, launchSignal, nil, mock.Anything, name, mock.Anything).Return(nil, nil).Once()
		require.NoError(t, (&Starter{TC: tc, Queue: "main"}).Launch(t.Context(), &Record{ID: bson.NewObjectID(), TenantID: "alice", Review: review}))
		tc.AssertExpectations(t)
	}
}

// A verdict answers only the review its id or its session was asked for.
func TestRequest_IsFoundByItsIDOrItsSession(t *testing.T) {
	one, two, run := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	rs := []Record{
		{Review: tasktier.ReviewCodex, State: StateRequested, Attempts: []Attempt{{RunID: one, Session: "codex-a", Problem: "gone"}, {RunID: two, Session: "codex-b"}}},
		{Review: tasktier.ReviewCheck, State: StateRequested, Attempts: []Attempt{{RunID: run}}},
	}
	assert.False(t, RequestOf(rs, one.Hex()).Open)
	assert.True(t, RequestOf(rs, two.Hex()).Open)
	assert.Nil(t, RequestOf(rs, run.Hex()), "a run's verdict comes from its runner")
	assert.Nil(t, RequestOf(rs, bson.NewObjectID().Hex()))

	q, several := RequestTo(rs, "codex-b")
	require.NotNil(t, q)
	assert.Equal(t, two, q.ID)
	assert.False(t, several)
	q, _ = RequestTo(rs, "codex-a")
	require.NotNil(t, q)
	assert.False(t, q.Open, "its request is over")
	q, _ = RequestTo(rs, "codex-c")
	assert.Nil(t, q)
	q, several = RequestTo(append(rs, Record{Review: tasktier.ReviewCodex, State: StateRequested, Attempts: []Attempt{{RunID: run, Session: "codex-b"}}}), "codex-b")
	assert.Nil(t, q)
	assert.True(t, several)
}
