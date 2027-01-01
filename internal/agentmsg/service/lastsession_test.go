package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type fbStore struct {
	agentmsg.Storage
	inserted []agentmsg.Message
}

func (s *fbStore) Insert(_ context.Context, m *agentmsg.Message) error {
	s.inserted = append(s.inserted, *m)
	return nil
}

type fbTasks struct {
	agentmsg.TaskReader
	t *taskmodel.Task
}

func (r fbTasks) FindByID(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return r.t, nil }

type fbIntervals []eventmodel.Interval

func (i fbIntervals) IntervalsForTask(context.Context, bson.ObjectID) ([]eventmodel.Interval, error) {
	return i, nil
}

type fbSessions map[string]*eventmodel.Session

func (s fbSessions) FindSession(_ context.Context, id string) (*eventmodel.Session, error) {
	if v, ok := s[id]; ok {
		return v, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func (s fbSessions) FindMCPSession(_ context.Context, name string) (*eventmodel.Session, error) {
	for _, v := range s {
		if v.MadeBy(name) {
			return v, nil
		}
	}
	return nil, agentevent.ErrSessionNotFound
}

// lastSessionEnv builds a service over a task with the given claim and
// session intervals; "old" ended earlier than "new".
func lastSessionEnv(t *testing.T, claim *taskmodel.Claim, newChannel bool) (*service.Service, *fbStore, context.Context, *taskmodel.Task) {
	t.Helper()
	now := utc.Now()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9", Claim: claim}
	seen := now.Add(-5 * time.Second)
	newer := &eventmodel.Session{SessionID: "new"}
	if newChannel {
		newer.ChannelSeenAt = &seen
	}
	earlier, later := now.Add(-3*time.Hour), now.Add(-time.Hour)
	store := &fbStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{t: tk}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Intervals: fbIntervals{
			{SessionID: "old", TaskID: tk.ID, From: now.Add(-5 * time.Hour), To: &earlier},
			{SessionID: "new", TaskID: tk.ID, From: now.Add(-2 * time.Hour), To: &later},
		},
		Sessions: fbSessions{"old": {SessionID: "old", ChannelSeenAt: &seen}, "new": newer},
	})
	require.NoError(t, err)
	return svc, store, tenant.Set(context.Background(), "u1"), tk
}

func owner(ctx context.Context) context.Context {
	return actor.Set(ctx, actor.Actor{ID: "u1", Type: actor.TypeUser})
}

// After release nobody holds the task: the owner's comment goes to the
// channel of the session that worked on it last, not to an older one.
func TestTaskChanged_NoClaim_GoesToLastSession(t *testing.T) {
	svc, store, ctx, tk := lastSessionEnv(t, nil, true)
	svc.TaskChanged(owner(ctx), task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "also check the hook"})
	svc.TaskChanged(owner(ctx), task.Change{TaskID: tk.ID, Kind: task.ChangeStatus, From: "review", To: "todo"})
	require.Len(t, store.inserted, 2)
	m := store.inserted[0]
	assert.Equal(t, "new", m.SessionID)
	assert.Equal(t, agentmsg.KindDirect, m.Kind)
	assert.Equal(t, "HERO-9 comment by the owner: also check the hook", m.Text)
	assert.Equal(t, "HERO-9 moved review → todo (by the owner)", store.inserted[1].Text)
}

// An active claim holder gets the task message and no second copy goes to a
// session.
func TestTaskChanged_ActiveClaim_HolderOnly(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#s1", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := lastSessionEnv(t, claim, true)
	svc.TaskChanged(owner(ctx), task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "hi"})
	require.Len(t, store.inserted, 1)
	assert.Equal(t, agentmsg.KindComment, store.inserted[0].Kind)
	assert.Empty(t, store.inserted[0].SessionID)
}

// A session without a live channel cannot be reached: nothing is queued.
func TestTaskChanged_LastSessionWithoutChannel_Nothing(t *testing.T) {
	svc, store, ctx, tk := lastSessionEnv(t, nil, false)
	svc.TaskChanged(owner(ctx), task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "hi"})
	assert.Empty(t, store.inserted)
}

// An agent's (or system's) own change is not echoed to the session.
func TestTaskChanged_AgentChange_NotEchoed(t *testing.T) {
	svc, store, ctx, tk := lastSessionEnv(t, nil, true)
	agent := actor.Set(ctx, actor.Actor{ID: "tok#new", Type: actor.TypeAgent, Name: "Claude"})
	svc.TaskChanged(agent, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "progress"})
	system := actor.Set(ctx, actor.Actor{ID: "hook", Type: actor.TypeSystem})
	svc.TaskChanged(system, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "auto"})
	assert.Empty(t, store.inserted)
}

// A client that names its session only when it claims comments as the token.
// That is not sent back to it either; another session that does name itself is
// somebody else.
func TestTaskChanged_ClaimBySessionID_NotEchoed(t *testing.T) {
	for id, want := range map[string]int{"tok": 0, "tok#codex-a": 0, "tok#7-100-5": 1, "new": 1} {
		svc, store, ctx, tk := lastSessionEnv(t, holder("tok#codex-a"), true)
		by := actor.Set(ctx, actor.Actor{ID: id, Type: actor.TypeAgent, Name: "Codex"})
		svc.TaskChanged(by, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "progress"})
		assert.Len(t, store.inserted, want, id)
	}
}

// What the claim holder itself does is not sent back to it, also when its
// plugin updated since it claimed and its name now has a start mark. Another
// process of the same token is somebody else.
func TestTaskChanged_HoldersOwnChange_NotEchoed(t *testing.T) {
	for id, want := range map[string]int{"tok#7-100": 0, "tok#7-100-5": 0, "tok#7-200-5": 1} {
		svc, store, ctx, tk := lastSessionEnv(t, holder("tok#7-100"), true)
		by := actor.Set(ctx, actor.Actor{ID: id, Type: actor.TypeAgent, Name: "Claude"})
		svc.TaskChanged(by, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "progress"})
		assert.Len(t, store.inserted, want, id)
	}
}

// iamhero itself tells the author that the tests failed; nobody listens when the session is closed.
func TestTellAuthor_TheLastSessionThatListens(t *testing.T) {
	for _, live := range []bool{true, false} {
		svc, store, ctx, tk := lastSessionEnv(t, nil, live)
		id := bson.NewObjectID()
		svc.TellAuthor(actor.Set(ctx, actor.Actor{ID: "tests", Type: actor.TypeSystem}), tk, id, "the tests failed")
		if !live {
			assert.Empty(t, store.inserted)
			continue
		}
		require.Len(t, store.inserted, 1)
		assert.Equal(t, "the tests failed", store.inserted[0].Text)
		assert.Equal(t, id, store.inserted[0].ID, "the store takes it once")
		assert.Equal(t, agentmsg.KindDirect, store.inserted[0].Kind)
	}
}
