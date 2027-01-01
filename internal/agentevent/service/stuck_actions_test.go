package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// actionStore is a one-session RecentSessionStorage.
type actionStore struct {
	agentevent.RecentSessionStorage
	sess     *model.Session
	unbound  bool
	released int
}

func (s *actionStore) FindSession(_ context.Context, id string) (*model.Session, error) {
	if s.sess == nil || s.sess.SessionID != id {
		return nil, agentevent.ErrSessionNotFound
	}
	c := *s.sess
	return &c, nil
}

func (s *actionStore) ReleaseBinding(context.Context, string, bson.ObjectID) (bool, error) {
	s.unbound = true
	return true, nil
}

type fakeMsgs struct {
	sent []string
	err  error
}

func (m *fakeMsgs) SendToSession(_ context.Context, _, text, _ string) (*agentmsg.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	m.sent = append(m.sent, text)
	return &agentmsg.Message{}, nil
}

// fakeTasks is a one-task store whose release mirrors the real conditional
// clear: it only clears while the claim is still the session's. race runs
// after the action's own checks and before the clear, standing in for another
// session claiming in between.
type fakeTasks struct {
	task     *taskmodel.Task
	released []string
	race     func(*taskmodel.Task)
}

func (f *fakeTasks) GetByKey(context.Context, string) (*taskmodel.Task, error) {
	c := *f.task
	return &c, nil
}

func (f *fakeTasks) ReleaseHeldBy(_ context.Context, id, by string) (*taskmodel.Task, error) {
	if f.race != nil {
		f.race(f.task)
	}
	if !f.task.Claim.ActiveAt(utc.Now()) || f.task.Claim.ActorID != by {
		return nil, errx.Conflict("you do not hold the claim on this task")
	}
	f.released = append(f.released, id)
	f.task.Claim = nil
	return f.task, nil
}

func claimOf(session string) *taskmodel.Claim {
	return &taskmodel.Claim{ActorID: "tok#" + session, ClaimedAt: utc.Now().Add(-time.Hour), ExpiresAt: utc.Now().Add(10 * time.Minute)}
}

func newActions(t *testing.T, mutate func(*model.Session)) (*StuckActions, *actionStore, *fakeMsgs, *fakeTasks) {
	t.Helper()
	s := holder(20 * time.Minute)
	s.LastEventAt = utc.Now().Add(-20 * time.Minute)
	tk := &taskmodel.Task{ID: *s.TaskID, Key: "DEMO-1", Claim: claimOf("s1")}
	if mutate != nil {
		mutate(&s)
	}
	st, msgs, tasks := &actionStore{sess: &s}, &fakeMsgs{}, &fakeTasks{task: tk}
	return &StuckActions{Store: st, Msgs: msgs, Tasks: tasks}, st, msgs, tasks
}

func TestStuckActions_NudgeSendsToTheHolder(t *testing.T) {
	a, _, msgs, _ := newActions(t, nil)
	require.NoError(t, a.Nudge(context.Background(), "s1", "DEMO-1"))
	require.Len(t, msgs.sent, 1)
	assert.Contains(t, msgs.sent[0], "DEMO-1")
	assert.Contains(t, msgs.sent[0], "20 min")
}

// The page may be a minute old: a session that moved to another task, let go
// of the task or ended is not nudged and loses nothing.
func TestStuckActions_NotTheHolderAnymoreDoesNothing(t *testing.T) {
	cases := map[string]func(*model.Session){
		"moved to another task": func(s *model.Session) { s.TaskKey = "DEMO-2" },
		"released":              func(s *model.Session) { s.TaskID, s.TaskKey = nil, "" },
		"ended":                 func(s *model.Session) { s.Closed = true },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a, st, msgs, tasks := newActions(t, mutate)
			assert.Equal(t, 409, errx.HTTPStatus(a.Nudge(context.Background(), "s1", "DEMO-1")))
			assert.Equal(t, 409, errx.HTTPStatus(a.ReleaseTask(context.Background(), "s1", "DEMO-1")))
			assert.Empty(t, msgs.sent)
			assert.Empty(t, tasks.released)
			assert.False(t, st.unbound)
		})
	}
}

func TestStuckActions_UnknownSessionIs404(t *testing.T) {
	a, _, _, _ := newActions(t, nil)
	assert.Equal(t, 404, errx.HTTPStatus(a.Nudge(context.Background(), "nope", "DEMO-1")))
}

// A dead session's refusal from the inbox reaches the owner unchanged, so it
// is told "ended", never "sent".
func TestStuckActions_NudgePassesOnTheDeadSessionError(t *testing.T) {
	a, _, msgs, _ := newActions(t, nil)
	dead := errx.Conflict("session s1 has ended; nobody would read the message, so it was not sent")
	msgs.err = dead
	err := a.Nudge(context.Background(), "s1", "DEMO-1")
	require.Error(t, err)
	assert.True(t, errors.Is(err, dead))
	assert.Equal(t, 409, errx.HTTPStatus(err))
}

func TestStuckActions_ReleaseDropsClaimAndBinding(t *testing.T) {
	a, st, _, tasks := newActions(t, nil)
	require.NoError(t, a.ReleaseTask(context.Background(), "s1", "DEMO-1"))
	assert.Len(t, tasks.released, 1)
	assert.True(t, st.unbound)
}

// The session row can outlive its claim: the claim expired and session B
// took the task. The owner's click on A's stale row must leave B alone.
func TestStuckActions_StaleRowDoesNotTouchANewerClaimant(t *testing.T) {
	a, st, msgs, tasks := newActions(t, nil)
	tasks.task.Claim = claimOf("s2")
	assert.Equal(t, 409, errx.HTTPStatus(a.ReleaseTask(context.Background(), "s1", "DEMO-1")))
	assert.Equal(t, 409, errx.HTTPStatus(a.Nudge(context.Background(), "s1", "DEMO-1")))
	assert.Equal(t, claimOf("s2").ActorID, tasks.task.Claim.ActorID)
	assert.Empty(t, tasks.released)
	assert.Empty(t, msgs.sent)
	assert.False(t, st.unbound)
}

// B claims after the checks passed but before the write: the conditional
// clear refuses and B keeps the lease; A's binding is not removed either.
func TestStuckActions_ClaimTakenBetweenCheckAndWriteIsKept(t *testing.T) {
	a, st, _, tasks := newActions(t, nil)
	tasks.race = func(tk *taskmodel.Task) { tk.Claim = claimOf("s2") }
	assert.Equal(t, 409, errx.HTTPStatus(a.ReleaseTask(context.Background(), "s1", "DEMO-1")))
	require.NotNil(t, tasks.task.Claim)
	assert.Equal(t, "tok#s2", tasks.task.Claim.ActorID)
	assert.False(t, st.unbound)
}

func TestStuckActions_ExpiredClaimIsRefused(t *testing.T) {
	a, _, _, tasks := newActions(t, nil)
	tasks.task.Claim.ExpiresAt = utc.Now().Add(-time.Minute)
	assert.Equal(t, 409, errx.HTTPStatus(a.ReleaseTask(context.Background(), "s1", "DEMO-1")))
}

type seenFor map[string]time.Time

func (m seenFor) RunnersSeen(context.Context) (map[string]time.Time, error) { return m, nil }

// A nudge is read against the state now: a session that has asked the owner
// something is waiting, not stuck, and a session whose machine went away
// cannot read it. Neither gets a message; a normal stuck session still does.
func TestStuckActions_NudgeRechecksWaitingAndGoneMachine(t *testing.T) {
	cases := map[string]func(*StuckActions, *fakeTasks){
		"open question": func(_ *StuckActions, f *fakeTasks) {
			f.task.Questions = []taskmodel.Question{{ID: "Q1", SessionID: "s1"}}
		},
		"machine gone": func(a *StuckActions, _ *fakeTasks) {
			a.Machines = seenFor{"laptop": utc.Now().Add(-time.Hour)}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a, _, msgs, tasks := newActions(t, func(s *model.Session) { s.Machine = "laptop" })
			change(a, tasks)
			assert.Equal(t, 409, errx.HTTPStatus(a.Nudge(context.Background(), "s1", "DEMO-1")))
			assert.Empty(t, msgs.sent)
		})
	}
	a, _, msgs, _ := newActions(t, func(s *model.Session) { s.Machine = "laptop" })
	a.Machines = seenFor{"laptop": utc.Now().Add(-time.Minute)}
	require.NoError(t, a.Nudge(context.Background(), "s1", "DEMO-1"))
	assert.Len(t, msgs.sent, 1)
}
