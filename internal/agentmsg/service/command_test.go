package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func holder(id string) *taskmodel.Claim {
	return &taskmodel.Claim{ActorID: id, ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
}

// The command goes to the last session as a direct message labelled
// "owner's instruction", with the reply hint naming the task.
func TestSendCommand_LastSession(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, true)
	sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "  run the tests  ")
	require.NoError(t, err)
	assert.Equal(t, "last", sid)
	require.Len(t, store.inserted, 1)
	m := store.inserted[0]
	assert.Equal(t, agentmsg.KindDirect, m.Kind)
	assert.Equal(t, "last", m.SessionID)
	assert.True(t, m.TaskID.IsZero(), "no task id: a later claim holder must not get a copy")
	assert.True(t, strings.HasPrefix(m.Text, "HERO-9 owner's instruction: run the tests\n"))
	assert.Contains(t, m.Text, `task_key "HERO-9"`)
}

// The claim holder's session (the part of its actor id after "#") wins over
// the last session when such a session exists and can receive.
func TestSendCommand_HolderSessionWins(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, holder("tok#asker"), true, true)
	sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
	require.NoError(t, err)
	assert.Equal(t, "asker", sid)
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "asker", store.inserted[0].SessionID)
}

func TestSendCommand_HolderFoundByItsMCPCalls(t *testing.T) {
	svc, _, ctx, tk := answerEnv(t, holder("tok#7-100-5"), true, true, true)
	sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
	require.NoError(t, err)
	assert.Equal(t, "s1", sid)
}

// The header after "#" is only a guess: an unknown id falls back to intervals.
func TestSendCommand_HolderGuessUnknown_FallsBackToLast(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, holder("tok#not-a-session"), true, true)
	sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
	require.NoError(t, err)
	assert.Equal(t, "last", sid)
	require.Len(t, store.inserted, 1)
}

// The holder's session cannot receive but the last one can: it still goes.
func TestSendCommand_HolderNotLive_TriesLastSession(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, holder("tok#asker"), false, true)
	sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
	require.NoError(t, err)
	assert.Equal(t, "last", sid)
	require.Len(t, store.inserted, 1)
}

// The holder's channel is late, as after a kill: the last session, which polls
// now, gets the command. Alone, the late one still gets it.
func TestSendCommand_LateHolderGivesWay(t *testing.T) {
	for lastLive, want := range map[bool]string{true: "last", false: "asker"} {
		svc, store, ctx, tk := answerEnv(t, holder("tok#asker"), false, lastLive, false, true)
		sid, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
		require.NoError(t, err)
		assert.Equal(t, want, sid)
		require.Len(t, store.inserted, 1)
	}
}

// No live channel: 409, nothing queued.
func TestSendCommand_NoLiveChannel_RefusedNothingQueued(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, false)
	_, err := svc.SendCommand(owner(ctx), tk.ID.Hex(), "go")
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindConflict, de.Kind())
	assert.Contains(t, err.Error(), "no iamhero channel")
	assert.Empty(t, store.inserted)
}

func TestSendCommand_Refusals(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, true)
	id := tk.ID.Hex()
	_, err := svc.SendCommand(owner(ctx), id, "   ")
	assertKind(t, err, errx.KindValidation)
	_, err = svc.SendCommand(owner(ctx), id, strings.Repeat("я", 3001))
	assertKind(t, err, errx.KindValidation)
	_, err = svc.SendCommand(owner(ctx), "not-an-id", "go")
	assertKind(t, err, errx.KindNotFound)
	agent := actor.Set(ctx, actor.Actor{ID: "tok#last", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SendCommand(agent, id, "go")
	assertKind(t, err, errx.KindForbidden)
	assert.Empty(t, store.inserted)
}

// A task no session ever worked on has nobody to send to.
func TestSendCommand_NoSessionKnown(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	store := &fbStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{t: tk}, Logger: zap.NewNop(),
		Intervals: fbIntervals{}, Sessions: fbSessions{},
	})
	require.NoError(t, err)
	_, err = svc.SendCommand(owner(tenant.Set(context.Background(), "u1")), tk.ID.Hex(), "go")
	assertKind(t, err, errx.KindConflict)
	assert.Empty(t, store.inserted)
}

func assertKind(t *testing.T, err error, kind errx.Kind) {
	t.Helper()
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, kind, de.Kind())
}
