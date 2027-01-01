//go:build integration

package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// failingTasks fails as often as it is told to, then stores.
type failingTasks struct {
	agentmsg.Assignments
	fails int
}

func (f *failingTasks) MarkAssignmentsSeen(ctx context.Context, session string, ids []bson.ObjectID, at time.Time) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("db down")
	}
	return f.Assignments.MarkAssignmentsSeen(ctx, session, ids, at)
}

// The assignment and the message that carries it are acknowledged by the session of the
// person they are for, and by nobody else. In a shared tenant others know its id.
func TestSeen_OnlyByTheSessionOfItsPerson(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	bg := context.Background()
	ses := container.Session("test_agentmsg_seen")
	require.NoError(t, ses.Connect(bg))
	t.Cleanup(func() { _ = ses.Client().Disconnect(bg) })
	store, tasks := storage.New(ses), taskstore.NewMongoStorage(ses, zap.NewNop())
	inbox := &failingTasks{Assignments: tasks}
	svc, err := service.New(service.Config{Storage: store, Tasks: tasks, Assignments: inbox, Logger: zap.NewNop()})
	require.NoError(t, err)

	alice := actor.WithOwner(tenant.Set(bg, "team"), "alice")
	bob := actor.WithOwner(tenant.Set(bg, "team"), "bob")
	now := utc.Now()
	message := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: "team", SessionID: "s1", Kind: agentmsg.KindDirect,
		Text: "DEMO-1 is yours", By: "alice", CreatedAt: now, ExpireAt: now.Add(time.Hour)}
	require.NoError(t, store.Insert(alice, message))
	work := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "team", Key: "DEMO-1", Title: "work", Status: taskmodel.StatusTodo}
	require.NoError(t, tasks.Create(alice, work))
	ok, err := tasks.SetAssignment(alice, work, &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", MessageID: message.ID.Hex(), AssignedAt: now, ExpiresAt: now.Add(time.Hour)}, nil, now)
	require.NoError(t, err)
	require.True(t, ok)

	marked := func() (task, inbox bool) {
		got, ferr := tasks.FindByID(alice, work.ID)
		require.NoError(t, ferr)
		m, ferr := store.FindMessage(alice, message.ID)
		require.NoError(t, ferr)
		return got.Assignment.SeenAt != nil, m.SeenAt != nil
	}
	nobody := func(who string, ctx context.Context, session string) {
		t.Helper()
		n, serr := svc.MarkSeen(ctx, session, []string{message.ID.Hex()})
		require.NoError(t, serr)
		assert.Zero(t, n, who)
		onTask, inInbox := marked()
		assert.False(t, onTask, who)
		assert.False(t, inInbox, who)
	}
	nobody("another member", bob, "s1")
	nobody("another session of hers", alice, "s2")
	leased, err := store.LeaseMany(alice, []agentmsg.LeaseScope{{SessionID: "s1", For: "s1"}}, "r1", now.Add(time.Minute), now, 1)
	require.NoError(t, err)
	require.Len(t, leased, 1)
	nobody("another member, a runner has it", bob, "s1")

	// One of his own beside hers does not open hers.
	his := *message
	his.ID, his.OwnerID, his.By = bson.NewObjectID(), "", "bob"
	require.NoError(t, store.Insert(bob, &his))
	n, err := svc.MarkSeen(bob, "s1", []string{his.ID.Hex(), message.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	onTask, inInbox := marked()
	assert.False(t, onTask)
	assert.False(t, inInbox)

	// Seen counts only when the task knows it too: the hook sends it again.
	inbox.fails = 1
	_, err = svc.MarkSeen(alice, "s1", []string{message.ID.Hex()})
	require.Error(t, err)
	_, inInbox = marked()
	assert.False(t, inInbox)
	n, err = svc.MarkSeen(alice, "s1", []string{strings.ToUpper(message.ID.Hex())})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	onTask, inInbox = marked()
	assert.True(t, onTask, "an id in upper case is the same id")
	assert.True(t, inInbox)
}
