//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// A run was told of it, then it waits. It becomes ready while a session without a claim is
// at work on it: it is told when that session is gone, once.
func TestWake_ABackReadyAgainWhileASessionWorksOnIt(t *testing.T) {
	for name, tc := range map[string]struct {
		waits, ready func(r *freedRig, k, dep *taskmodel.Task)
	}{
		"its date comes": {
			waits: func(r *freedRig, k, _ *taskmodel.Task) {
				r.change(k, bson.M{"status": taskmodel.StatusTodo, "deferUntil": r.at().Add(3 * time.Minute)})
			},
			ready: func(*freedRig, *taskmodel.Task, *taskmodel.Task) {},
		},
		"its last dependency is closed": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) {
				r.change(k, bson.M{"status": taskmodel.StatusTodo, "dependsOn": []bson.ObjectID{dep.ID}})
			},
			ready: func(r *freedRig, _, dep *taskmodel.Task) { r.closes(dep) },
		},
		"its last subtask is closed": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) {
				r.change(k, bson.M{"status": taskmodel.StatusTodo})
				r.change(dep, bson.M{"parentTaskID": k.ID})
			},
			ready: func(r *freedRig, _, dep *taskmodel.Task) { r.closes(dep) },
		},
		"its last subtask is put off to someday": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) { r.change(dep, bson.M{"parentTaskID": k.ID}) },
			ready: func(r *freedRig, _, dep *taskmodel.Task) {
				r.moves(dep, taskmodel.StatusInProgress, taskmodel.StatusSomeday)
			},
		},
		"its hold ends": {
			waits: func(r *freedRig, k, _ *taskmodel.Task) {
				r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress, "heldLog": bson.A{taskmodel.HeldChange{At: r.at()}}})
			},
			ready: func(r *freedRig, k, _ *taskmodel.Task) {
				r.change(k, bson.M{"status": taskmodel.StatusInProgress, "heldLog": append(r.task(k).HeldLog, taskmodel.HeldChange{At: r.at(), Ended: true})})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k := r.back("DEMO-81", "")
			r.skip += freedLater
			require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
			dep := r.put("DEMO-90", taskmodel.StatusInProgress, "", nil)
			tc.waits(r, k, dep)
			r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "works", "taskID": k.ID, "lastEventAt": r.at().Add(4 * time.Minute)})
			r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "works", "taskID": k.ID, "from": r.at()})
			r.skip += 4 * time.Minute
			tc.ready(r, k, dep)
			assert.Zero(t, r.next("DEMO-82"), "a session works on it")
			r.session("works", bson.M{"closed": true})
			assert.Equal(t, 1, r.next("DEMO-83"))
			assert.Zero(t, r.next("DEMO-84"))
		})
	}
}

// Its last dependency is closed a second before a look that is due for another reason. That
// look does not see the closing yet, and the next one does: only that one tells it.
func TestWake_ABackReadyRightBeforeALook(t *testing.T) {
	r := newFreed(t)
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	dep := r.put("DEMO-90", taskmodel.StatusInProgress, "", nil)
	r.change(k, bson.M{"status": taskmodel.StatusTodo, "dependsOn": []bson.ObjectID{dep.ID}})
	r.review("DEMO-82")
	r.skip += freedLater
	r.closes(dep)
	r.skip += time.Second
	assert.Equal(t, []int{0, 1, 0}, []int{canStart(r.look(), "DEMO-81"), r.next("DEMO-83"), r.next("DEMO-84")})
}
