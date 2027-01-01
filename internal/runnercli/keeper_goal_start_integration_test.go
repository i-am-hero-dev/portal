//go:build night

package runnercli

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
)

// Somebody asks for the session after the hub allowed the turn, while the
// answer is on its way to the runner: the turn does not start.
func TestGoal_AskedForWhileTheTurnIsOnItsWay(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(e *sendEnv){
		"take over asked": func(e *sendEnv) {
			assert.NoError(e.t, e.runs.Set(context.Background(), e.rn.TenantID, e.run.ID, bson.D{{Key: "takeOverAfter", Value: true}}))
		},
		"task closed": func(e *sendEnv) {
			_, err := e.tasks().UpdateByID(context.Background(), e.fresh().TaskID, bson.M{"$set": bson.M{"status": "done"}})
			assert.NoError(e.t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startGoalEnv(t, goalAgent)
			e.want("second goal")
			e.handed(2)
			var once atomic.Bool
			e.losing(func(q *proto.CommandRequest) bool {
				if q.Op == proto.CommandClose && q.Goal > 0 && once.CompareAndSwap(false, true) {
					change(e)
				}
				return false
			})
			r := e.ends()
			require.True(t, once.Load())
			require.Zero(t, e.messages(goalMessage))
			require.Len(t, e.goalTurns(), 1)
			require.Equal(t, proto.CommandCancelled, e.goalTurns()[0].State)
			require.Zero(t, *r.ExitCode, "the work itself had finished")
		})
	}
}

// Take over asked after the start was confirmed waits for that turn, like one
// asked in the middle of any turn, and no other turn follows.
func TestGoal_TakeOverAfterTheStartWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.want("second goal")
	e.handed(2)
	var once atomic.Bool
	e.losing(func(q *proto.CommandRequest) bool {
		if q.Op == proto.CommandStart && once.CompareAndSwap(false, true) {
			assert.NoError(t, e.runs.Set(context.Background(), e.rn.TenantID, e.run.ID, bson.D{{Key: "takeOverAfter", Value: true}}))
			e.want("third goal")
		}
		return false
	})
	e.ends()
	require.True(t, once.Load())
	require.Equal(t, 1, e.messages(goalMessage))
	require.Len(t, e.goalTurns(), 1)
	require.Equal(t, proto.CommandExecuted, e.goalTurns()[0].State)
}

// The answer to the start is lost: the runner does not know whether it may
// send the message, so it does not.
func TestGoal_AnswerToTheStartIsLost(t *testing.T) {
	t.Parallel()
	e := startGoalEnv(t, goalAgent)
	e.want("second goal")
	e.handed(2)
	var once atomic.Bool
	e.losing(func(q *proto.CommandRequest) bool {
		return q.Op == proto.CommandStart && once.CompareAndSwap(false, true)
	})
	r := e.ends()
	require.True(t, once.Load())
	require.Zero(t, e.messages(goalMessage))
	require.Equal(t, proto.CommandUncertain, e.goalTurns()[0].State)
	require.Zero(t, *r.ExitCode)
}
