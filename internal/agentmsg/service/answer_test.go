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

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// answerEnv: the task's last session is "last"; "asker" is the session that
// asked the question; "s1" is the session of a claim by "tok#s1". Each has a
// live channel or not by its flag.
func answerEnv(t *testing.T, claim *taskmodel.Claim, askerLive, lastLive bool, holderLive ...bool) (*service.Service, *fbStore, context.Context, *taskmodel.Task) {
	t.Helper()
	now := utc.Now()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9", Claim: claim}
	seen := now.Add(-5 * time.Second)
	asker, last := &eventmodel.Session{SessionID: "asker"}, &eventmodel.Session{SessionID: "last"}
	if askerLive {
		asker.ChannelSeenAt = &seen
	}
	if lastLive {
		last.ChannelSeenAt = &seen
	}
	if len(holderLive) > 1 && holderLive[1] {
		late := now.Add(-2 * time.Minute)
		asker.ChannelSeenAt = &late
	}
	holder := &eventmodel.Session{SessionID: "s1", MCPCallers: []string{"tok#7-100-5"}}
	if len(holderLive) > 0 && holderLive[0] {
		holder.ChannelSeenAt = &seen
	}
	later := now.Add(-time.Hour)
	store := &fbStore{}
	svc, err := service.New(service.Config{
		Storage: store, Tasks: fbTasks{t: tk}, Logger: zap.NewNop(), Clock: func() time.Time { return now },
		Intervals: fbIntervals{{SessionID: "last", TaskID: tk.ID, From: now.Add(-2 * time.Hour), To: &later}},
		Sessions:  fbSessions{"asker": asker, "last": last, "s1": holder},
	})
	require.NoError(t, err)
	return svc, store, tenant.Set(context.Background(), "u1"), tk
}

func answerChange(tk *taskmodel.Task, session string) task.Change {
	return task.Change{TaskID: tk.ID, Kind: task.ChangeAnswer, SessionID: session, Text: "HERO-9 Q1 answered: yes"}
}

// The answer reaches the session that asked, even when another session
// worked on the task last.
func TestAnswer_ReachesAskingSession(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	require.Len(t, store.inserted, 1)
	m := store.inserted[0]
	assert.Equal(t, "asker", m.SessionID)
	assert.Equal(t, agentmsg.KindDirect, m.Kind)
	assert.Equal(t, "HERO-9 Q1 answered: yes", m.Text)
}

// The asking session is live and the task is claimed by someone else: only
// the asker gets it, the holder is not messaged a second time.
func TestAnswer_AskingSessionWinsOverHolder(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#s1", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := answerEnv(t, claim, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "asker", store.inserted[0].SessionID)
}

// The asker has no live channel: the claim holder's live session gets it as
// a direct message.
func TestAnswer_AskerNotLive_GoesToHolder(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#s1", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := answerEnv(t, claim, false, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	require.Len(t, store.inserted, 1)
	m := store.inserted[0]
	assert.Equal(t, "s1", m.SessionID)
	assert.Equal(t, agentmsg.KindDirect, m.Kind)
	assert.Equal(t, "HERO-9 Q1 answered: yes", m.Text)
}

// A Claude session claims under the name its MCP calls carry, not under its
// id: a question asked without session_id still reaches the claim holder.
func TestAnswer_HolderFoundByItsMCPCalls(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#7-100-5", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := answerEnv(t, claim, false, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "s1", store.inserted[0].SessionID)

	claim.ExpiresAt = utc.Now().Add(-time.Minute)
	svc, store, ctx, tk = answerEnv(t, claim, false, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "last", store.inserted[0].SessionID, "an expired claim holds nothing")

	claim = &taskmodel.Claim{ActorID: "tok", ActorName: "Codex", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk = answerEnv(t, claim, false, true, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "last", store.inserted[0].SessionID, "a holder that reports no name")
}

// A claim whose session is not live does not swallow the answer: the last
// live session gets it; with no live session at all nothing is queued.
func TestAnswer_HolderNotLive_FallsBackOrNothing(t *testing.T) {
	claim := &taskmodel.Claim{ActorID: "tok#s1", ActorName: "Claude", ExpiresAt: utc.Now().Add(time.Hour)}
	svc, store, ctx, tk := answerEnv(t, claim, false, true, false)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "last", store.inserted[0].SessionID)

	svc, store, ctx, tk = answerEnv(t, claim, false, false, false)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	assert.Empty(t, store.inserted, "a claim without a live channel queues nothing")
}

// No session_id was given and nobody holds the task: the last session.
func TestAnswer_NoSessionID_NoClaim_GoesToLastSession(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "last", store.inserted[0].SessionID)
	assert.Equal(t, agentmsg.KindDirect, store.inserted[0].Kind)
}

// An asker that cannot be reached falls back to the last session.
func TestAnswer_AskerNotLive_NoClaim_GoesToLastSession(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, true)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "last", store.inserted[0].SessionID)
}

// No live channel anywhere: nothing is queued.
func TestAnswer_NoLiveChannel_NothingQueued(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, false, false)
	svc.TaskChanged(owner(ctx), answerChange(tk, "asker"))
	svc.TaskChanged(owner(ctx), answerChange(tk, ""))
	assert.Empty(t, store.inserted)
}

// Several answers in one change keep every line (a comment is cut to 500
// runes, an answer is not).
func TestAnswer_ListKeepsAllLines(t *testing.T) {
	svc, store, ctx, tk := answerEnv(t, nil, true, true)
	c := answerChange(tk, "asker")
	line := "HERO-9 Q1 answered: first"
	for i := 0; i < 4; i++ {
		line += "\nHERO-9 Q" + string(rune('2'+i)) + " answered: " + strings.Repeat("x", 300)
	}
	c.Text = line
	svc.TaskChanged(owner(ctx), c)
	require.Len(t, store.inserted, 1)
	assert.Equal(t, line, store.inserted[0].Text)
}

// A returned question takes the same way as an answer and is signed by the
// triage, not by the owner; without the asker it reaches the last session.
func TestReturned_ReachesTheAskerOrTheLastSession(t *testing.T) {
	for _, askerLive := range []bool{true, false} {
		svc, store, ctx, tk := answerEnv(t, nil, askerLive, true)
		ctx = actor.Set(ctx, actor.Actor{ID: "question-triage", Type: actor.TypeSystem, Name: "question triage"})
		svc.TaskChanged(ctx, task.Change{TaskID: tk.ID, Kind: task.ChangeReturned, SessionID: "asker", Text: "HERO-9 Q1 did not go to the owner"})
		require.Len(t, store.inserted, 1)
		want := "last"
		if askerLive {
			want = "asker"
		}
		assert.Equal(t, want, store.inserted[0].SessionID)
		assert.Equal(t, "question triage", store.inserted[0].By)
		assert.Equal(t, "HERO-9 Q1 did not go to the owner", store.inserted[0].Text)
	}
}
