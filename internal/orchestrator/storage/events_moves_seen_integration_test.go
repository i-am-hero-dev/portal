//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A task that its busy session has seen stays there. A back that the session has not
// seen can move, even though it wrote the commit: it is busy.
func TestMoves_ASeenTaskStays(t *testing.T) {
	r := newHand(t)
	now, sha := r.now, strings.Repeat("b", 40)
	r.open("busy", bson.M{"taskID": bson.NewObjectID()})
	r.open("idle", nil)
	handed := func(key string, seen any) *taskmodel.Task {
		message := bson.NewObjectID()
		r.insert("agent_messages", bson.M{"_id": message, "tenantID": r.tenant, "sessionID": "busy", "seenAt": seen})
		return r.put(key, taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
			k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "busy", MessageID: message.Hex(), AssignedAt: now, ExpiresAt: now.Add(5 * time.Hour)}
		})
	}
	handed("DEMO-51", nil)
	handed("DEMO-52", now)
	back := handed("DEMO-53", nil)
	r.written(back, "busy", sha, now.Add(-time.Hour))
	r.verdict(back, taskmodel.ReviewBack, sha, now.Add(time.Second))
	moves, err := r.events.Moves(r.ctx, r.project, []string{"busy", "idle"}, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, []orchestrator.Handed{{TaskKey: "DEMO-51", SessionID: "busy"}, {TaskKey: "DEMO-53", SessionID: "busy"}}, moves.Tasks)
	assert.Equal(t, []string{"idle"}, moves.Free)
}
