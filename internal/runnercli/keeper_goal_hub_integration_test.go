//go:build night

package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/utc"
)

// goalHub is a hosted run at the hub, with an open task and no runner process.
func goalHub(t *testing.T) (runs *storage.RunStorage, r func() *model.Run, call func(*proto.CommandRequest) proto.CommandReply) {
	t.Helper()
	svc, rn, run, db := commandFixtureDB(t)
	runs = svc.Runs.(*storage.RunStorage)
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	task := bson.NewObjectID()
	require.NoError(t, runs.Set(ctx, rn.TenantID, run.ID, bson.D{{Key: "mode", Value: model.ModeAuto}, {Key: "pipeline", Value: model.SessionPipeline}, {Key: "taskID", Value: task}}))
	_, err := db.Collection("tasks").InsertOne(ctx, bson.M{"_id": task, "tenantID": rn.TenantID, "status": "in_progress"})
	require.NoError(t, err)
	r = func() *model.Run {
		got, e := runs.Get(ctx, rn.TenantID, run.ID)
		require.NoError(t, e)
		return got
	}
	call = func(q *proto.CommandRequest) proto.CommandReply {
		q.Session = "session"
		reply, e := svc.Exchange(ctx, rn, run.ID.Hex(), q)
		require.NoError(t, e)
		return reply
	}
	call(&proto.CommandRequest{Op: proto.CommandOpen, Keeper: "k"})
	return runs, r, call
}

// An agent that changes its own task in every turn does not go on for ever.
func TestGoal_AtMostFiveTurns(t *testing.T) {
	t.Parallel()
	runs, r, call := goalHub(t)
	for v := int64(1); v <= model.MaxGoalTurns+1; v++ {
		ok, err := runs.SetGoal(t.Context(), r(), v-1, &model.SessionGoal{Version: v, Text: "goal", At: utc.Now()})
		require.NoError(t, err)
		require.True(t, ok)
		c := call(&proto.CommandRequest{Op: proto.CommandClose, Goal: 1}).Command
		if v > model.MaxGoalTurns {
			require.Nil(t, c)
			break
		}
		require.Equal(t, v, c.Goal.Version)
		require.EqualValues(t, v, r().Goal.Turns, "a new version keeps the count")
	}
	require.EqualValues(t, model.MaxGoalTurns, r().Goal.TurnFor)
}

// A session that cannot take a version is not asked again and gets no turn.
func TestGoal_Refused(t *testing.T) {
	t.Parallel()
	runs, r, call := goalHub(t)
	ok, err := runs.SetGoal(t.Context(), r(), 0, &model.SessionGoal{Version: 2, Text: "goal", At: utc.Now()})
	require.NoError(t, err)
	require.True(t, ok)
	next := &proto.CommandRequest{Op: proto.CommandNext, Goal: 1}
	c := call(next).Command
	require.Equal(t, proto.CommandGoal, c.Kind)
	require.Equal(t, c.ID, call(next).Command.ID, "offered again until there is a receipt")
	call(&proto.CommandRequest{Op: proto.CommandReceipt, Kind: proto.CommandGoal, ID: c.ID, Keeper: c.Keeper, State: proto.CommandFailed})
	require.EqualValues(t, 2, r().Goal.Refused)
	require.Equal(t, "message", call(next).Command.Kind)
	require.Nil(t, call(&proto.CommandRequest{Op: proto.CommandClose, Goal: 1}).Command)
}

// A runner from before goals sends no version: it is never handed a goal, which
// it would pass on as a message, and never a goal turn.
func TestGoal_OlderRunner(t *testing.T) {
	svc, rn, r := commandFixture(t)
	runs := svc.Runs.(*storage.RunStorage)
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	require.NoError(t, runs.Set(ctx, rn.TenantID, r.ID, bson.D{{Key: "goal", Value: model.SessionGoal{Version: 2, Text: "second goal"}}}))
	call := func(q *proto.CommandRequest) proto.CommandReply {
		q.Session = "session"
		reply, err := svc.Exchange(ctx, rn, r.ID.Hex(), q)
		require.NoError(t, err)
		return reply
	}
	call(&proto.CommandRequest{Op: proto.CommandOpen, Keeper: "k"})
	require.Equal(t, "message", call(&proto.CommandRequest{Op: proto.CommandNext}).Command.Kind)
	require.Nil(t, call(&proto.CommandRequest{Op: proto.CommandClose}).Command)
}
