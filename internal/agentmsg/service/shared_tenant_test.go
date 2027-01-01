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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ownedSessions answers like the storage: a person finds only their own.
type ownedSessions struct{ of map[string]string } // session -> person

func (o ownedSessions) FindSession(ctx context.Context, id string) (*eventmodel.Session, error) {
	seen := utc.Now()
	all := fbSessions{}
	if id == "asked" && actor.Owner(ctx) == "alice" {
		return &eventmodel.Session{SessionID: id}, nil // reported, but no live channel
	}
	for sid, person := range o.of {
		if person == actor.Owner(ctx) {
			all[sid] = &eventmodel.Session{SessionID: sid, ChannelSeenAt: &seen}
		}
	}
	return all.FindSession(ctx, id)
}

// FindMCPSession: every member has a session with the same caller id.
func (o ownedSessions) FindMCPSession(ctx context.Context, name string) (*eventmodel.Session, error) {
	for sid, person := range o.of {
		if name == "tok#7-1-5" && person == actor.Owner(ctx) {
			return o.FindSession(ctx, sid)
		}
	}
	return nil, agentevent.ErrSessionNotFound
}

// sharedEnv is a task alice's session "old" worked on first and bob's "new" last.
func sharedEnv(t *testing.T, claim *taskmodel.Claim) (*service.Service, *fbStore, context.Context, *taskmodel.Task) {
	t.Helper()
	now := utc.Now()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-9", Claim: claim}
	earlier, later := now.Add(-3*time.Hour), now.Add(-time.Hour)
	store := &fbStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{t: tk}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Intervals: fbIntervals{
			{SessionID: "old", TaskID: tk.ID, From: now.Add(-5 * time.Hour), To: &earlier},
			{SessionID: "new", TaskID: tk.ID, From: now.Add(-2 * time.Hour), To: &later},
		},
		Sessions: ownedSessions{of: map[string]string{"old": "alice", "new": "bob"}},
	})
	require.NoError(t, err)
	return svc, store, tenant.Set(context.Background(), "team"), tk
}

// One's own older session is told, not the newer one of another member.
func TestSharedTenant_CommentGoesToOnesOwnLastSession(t *testing.T) {
	svc, store, ctx, tk := sharedEnv(t, nil)
	svc.TaskChanged(actor.WithOwner(owner(ctx), "alice"), task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "hi"})
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "old", store.inserted[0].SessionID)

	svc.TaskChanged(actor.WithOwner(owner(ctx), "carol"), task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "hi"})
	assert.Len(t, store.inserted, 1, "carol has no session on the task")
}

func TestSharedTenant_CommandGoesToOnesOwnSession(t *testing.T) {
	svc, _, ctx, tk := sharedEnv(t, nil)
	sid, err := svc.SendCommand(actor.WithOwner(owner(ctx), "alice"), tk.ID.Hex(), "run the tests")
	require.NoError(t, err)
	assert.Equal(t, "old", sid)

	_, err = svc.SendCommand(actor.WithOwner(owner(ctx), "carol"), tk.ID.Hex(), "run the tests")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.NotContains(t, err.Error(), "new", "another member's session is not named")
}

// bob's agent asked and still holds the task. Whoever answers, also alice whose
// own older session is live, the answer is queued on the shared task.
func TestSharedTenant_AnswerReachesAnotherMembersHolder(t *testing.T) {
	for _, person := range []string{"carol", "alice"} {
		claim := &taskmodel.Claim{ActorID: "tok#new", OwnerID: "bob", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
		svc, store, ctx, tk := sharedEnv(t, claim)
		svc.TaskChanged(actor.WithOwner(owner(ctx), person), task.Change{TaskID: tk.ID, Kind: task.ChangeAnswer, SessionID: "new", Text: "DEMO-9 Q1 answered: yes"})
		require.Len(t, store.inserted, 1, person)
		m := store.inserted[0]
		assert.Empty(t, m.SessionID, person)
		assert.Equal(t, tk.ID, m.TaskID)
		assert.Equal(t, agentmsg.KindComment, m.Kind)
		assert.Contains(t, m.Text, "Q1 answered: yes")
	}
}

// The same process name on two machines: the claim is bob's, so alice's session
// of that name is not taken for the holder.
func TestSharedTenant_HolderNameIsLookedUpForItsOwnPerson(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#7-1-5", OwnerID: "bob", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	for person, want := range map[string]string{"alice": "", "bob": "new"} {
		svc, store, ctx, tk := sharedEnv(t, claim)
		svc.TaskChanged(actor.WithOwner(owner(ctx), person), task.Change{TaskID: tk.ID, Kind: task.ChangeAnswer, Text: "DEMO-9 Q1 answered: yes"})
		require.Len(t, store.inserted, 1, person)
		assert.Equal(t, want, store.inserted[0].SessionID, person)
	}
}

// The triage gives a question back in the name of the person whose agent
// asked: it reaches that session, or their live one when it is gone.
func TestSharedTenant_ReturnedQuestionReachesTheAsker(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#not-live", OwnerID: "bob", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	for asker, want := range map[string]string{"new": "new", "gone": "new"} {
		svc, store, ctx, tk := sharedEnv(t, claim)
		ctx = actor.WithOwner(actor.Set(ctx, actor.Actor{ID: "question-triage", Type: actor.TypeSystem, Name: "question triage"}), "bob")
		svc.TaskChanged(ctx, task.Change{TaskID: tk.ID, Kind: task.ChangeReturned, SessionID: asker, Text: "DEMO-9 Q1 did not go to the owner"})
		require.Len(t, store.inserted, 1, asker)
		assert.Equal(t, want, store.inserted[0].SessionID)
		assert.Contains(t, store.inserted[0].Text, "did not go to the owner")
	}
}

// The asker was one's own but is gone, and its claim still runs: the answer goes
// to one's session that is live, not to a queue nobody reads.
func TestSharedTenant_AnswerToOnesOwnDeadSessionReachesTheLiveOne(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#asked", OwnerID: "alice", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := sharedEnv(t, claim)
	svc.TaskChanged(actor.WithOwner(owner(ctx), "alice"), task.Change{TaskID: tk.ID, Kind: task.ChangeAnswer, SessionID: "asked", Text: "DEMO-9 Q1 answered: yes"})
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "old", store.inserted[0].SessionID)

	// Also when the agent did not say which session it is.
	svc.TaskChanged(actor.WithOwner(owner(ctx), "alice"), task.Change{TaskID: tk.ID, Kind: task.ChangeAnswer, Text: "DEMO-9 Q2 answered: no"})
	require.Len(t, store.inserted, 2)
	assert.Equal(t, "old", store.inserted[1].SessionID)
}
