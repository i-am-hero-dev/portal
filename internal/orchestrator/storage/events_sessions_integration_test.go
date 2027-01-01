//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// hooks stores what the hooks of a session in the project's folder report, at the
// time that clock says.
func (r *handRig) hooks(clock func() time.Time) func(event string) {
	store := eventstore.NewMongoStorage(r.ses)
	require.NoError(r.t, store.EnsureIndexes(r.ctx))
	require.NoError(r.t, store.InsertRoute(r.ctx, &eventmodel.Route{ProjectID: r.project, ProjectKey: "DEMO", Kind: eventmodel.RouteCwdPrefix, Pattern: "/demo"}))
	events, err := eventsvc.New(eventsvc.Config{Storage: store, Tasks: taskmocks.NewService(r.t), Routes: store, Logger: zap.NewNop(), Clock: clock})
	require.NoError(r.t, err)
	return func(event string) {
		name, source, _ := strings.Cut(event, ":") // SessionStart:compact, as Claude Code names it
		_, ierr := events.Ingest(r.ctx, &agentevent.IngestInput{Machine: "studio", Payload: map[string]any{
			"session_id": "new", "hook_event_name": name, "source": source, "cwd": "/demo", "_iamhero": map[string]any{"process": map[string]any{"pid": 7.0, "tty": "ttys001"}},
		}})
		require.NoError(r.t, ierr)
	}
}

// handedToS1 is a task that waits behind the session s1.
func (r *handRig) handedToS1() {
	r.put("DEMO-9", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{SessionID: "s1", ExpiresAt: r.now.Add(time.Hour)}
	})
}

func (r *handRig) freeOf(at time.Time) []string {
	r.t.Helper()
	moves, err := r.events.Moves(r.ctx, r.project, []string{"s1", "new"}, at)
	require.NoError(r.t, err)
	return moves.Free
}

// A permission it asks for in its first turn, or a compaction, does not make a
// session free: nothing moves to it.
func TestMoves_AFirstTurnIsNotFree(t *testing.T) {
	r := newHand(t)
	hook := r.hooks(func() time.Time { return r.now })
	hook(eventmodel.HookSessionStart)
	require.NoError(t, eventstore.NewMongoStorage(r.ses).TouchChannels(r.ctx, []string{"new"}, r.now))
	r.handedToS1()
	hook(eventmodel.HookNotification)
	assert.Equal(t, []string{"new"}, r.freeOf(r.now), "it only waits for input")
	hook("UserPromptSubmit")
	for _, sign := range []string{eventmodel.HookNotification, eventmodel.HookSessionStart, compaction} {
		hook(sign)
		assert.Empty(t, r.freeOf(r.now), sign)
	}
}

// One that began to work at once is free after its first turn, not before, also
// when that turn was long. The ends of later turns are no news.
func TestBetween_ASessionThatWorksIsFreeLater(t *testing.T) {
	r := newHand(t)
	clock := r.now
	hook := r.hooks(func() time.Time { return clock })
	read := clock
	idle := func() (found bool) {
		t.Helper()
		clock = clock.Add(65 * time.Second)
		events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Sessions: []string{"new"}, Since: read, Until: clock})
		require.NoError(t, err)
		read = clock
		for _, e := range events {
			found = found || e.Kind == model.EventIdle && e.SessionID == "new"
		}
		return found
	}
	hook(eventmodel.HookSessionStart)
	hook("UserPromptSubmit")
	require.NoError(t, eventstore.NewMongoStorage(r.ses).TouchChannels(r.ctx, []string{"new"}, clock.Add(24*time.Hour)))
	assert.False(t, idle())
	clock = clock.Add(45 * time.Minute)
	hook(eventmodel.HookStop)
	assert.True(t, idle())
	r.told(model.Reason{Kind: model.EventIdle, Who: "new"}, clock)
	hook("UserPromptSubmit")
	clock = clock.Add(65 * time.Second)
	hook(eventmodel.HookStop)
	assert.False(t, idle())
}

// An assignment that waits behind a busy session can move to a new one.
func TestMoves_ANewSessionIsFree(t *testing.T) {
	r := newHand(t)
	r.hooks(func() time.Time { return r.now })(eventmodel.HookSessionStart)
	_, err := r.ses.Collection("agent_sessions").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "new"}, bson.M{"$set": bson.M{"channelSeenAt": r.now}})
	require.NoError(t, err)
	r.handedToS1()
	assert.Equal(t, []string{"new"}, r.freeOf(r.now))
}

// told stores a run that was woken by the reason, read up to through and finished
// its turn.
func (r *handRig) told(why model.Reason, through time.Time) {
	r.t.Helper()
	id := bson.NewObjectID()
	require.NoError(r.t, storage.New(r.ses).AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: model.RoleOrchestrator, At: through, Through: through, Log: model.NewLog([]model.Reason{why})}))
	r.insert("agent_runs", bson.M{"_id": id, "tenantID": r.tenant, "state": "cleaned", "exitCode": 0, "sessionHigh": 3})
}
