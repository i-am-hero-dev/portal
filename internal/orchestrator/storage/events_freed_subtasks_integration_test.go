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

// sub puts a subtask of k.
func (r *freedRig) sub(key, status string, k *taskmodel.Task) *taskmodel.Task {
	return r.put(key, status, "", func(t *taskmodel.Task) { t.ParentTaskID = &k.ID })
}

// A run was told of it. A subtask is added and closed, and nobody has the back: one more
// run is told that it can be started.
func TestWake_ABackWhoseSubtaskIsClosed(t *testing.T) {
	r := newFreed(t)
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	sub := r.sub("DEMO-90", taskmodel.StatusInProgress, k)
	assert.Zero(t, r.next("DEMO-82"), "it waits for its subtask")
	r.closes(sub)
	r.skip += time.Minute
	assert.Equal(t, 1, r.next("DEMO-83"))
	assert.Zero(t, r.next("DEMO-84"))
}

// A run was told of it, and nobody has it since. What happens then ends no wait, so no other
// run is told.
func TestWake_ABackThatStaysFreeIsToldOnce(t *testing.T) {
	for name, happens := range map[string]func(r *freedRig, k, other *taskmodel.Task){
		"somebody puts it back to todo": func(r *freedRig, k, _ *taskmodel.Task) {
			r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusTodo)
		},
		"a subtask for someday is cancelled": func(r *freedRig, _, other *taskmodel.Task) {
			r.moves(other, taskmodel.StatusSomeday, taskmodel.StatusCancelled)
		},
		"a closed subtask is cancelled": func(r *freedRig, _, other *taskmodel.Task) {
			r.moves(other, taskmodel.StatusDone, taskmodel.StatusCancelled)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k := r.back("DEMO-81", "")
			sub := r.sub("DEMO-90", taskmodel.StatusSomeday, k)
			if name == "a closed subtask is cancelled" {
				r.closes(sub)
			}
			r.skip += freedLater
			require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
			r.skip += time.Minute
			happens(r, k, sub)
			r.skip += time.Minute
			assert.Zero(t, r.next("DEMO-82"))
			assert.Zero(t, r.next("DEMO-83"))
		})
	}
}

// The first run that hears of it gets an ordinary event, and it has a subtask for someday,
// which holds nothing. That run counts as told, so no other one is.
func TestWake_ABackWithASubtaskForSomedayIsToldOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		waits, ready func(r *freedRig, k, dep *taskmodel.Task)
	}{
		"its date comes": {
			waits: func(r *freedRig, k, _ *taskmodel.Task) {
				r.change(k, bson.M{"deferUntil": r.at().Add(3 * time.Minute)})
			},
			ready: func(*freedRig, *taskmodel.Task, *taskmodel.Task) {},
		},
		"its last dependency is closed": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) {
				r.change(k, bson.M{"dependsOn": []bson.ObjectID{dep.ID}})
			},
			ready: func(r *freedRig, _, dep *taskmodel.Task) { r.closes(dep) },
		},
		"somebody puts it back to todo": {
			waits: func(*freedRig, *taskmodel.Task, *taskmodel.Task) {},
			ready: func(r *freedRig, k, _ *taskmodel.Task) {
				r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusTodo)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k, dep := r.back("DEMO-81", ""), r.put("DEMO-90", taskmodel.StatusInProgress, "", nil)
			r.sub("DEMO-91", taskmodel.StatusSomeday, k)
			if name != "somebody puts it back to todo" {
				r.change(k, bson.M{"status": taskmodel.StatusTodo})
			}
			tc.waits(r, k, dep)
			r.skip += 4 * time.Minute
			tc.ready(r, k, dep)
			r.skip += freedLater
			assert.Equal(t, 1, canStart(r.look(), "DEMO-81"))
			assert.Zero(t, r.next("DEMO-82"))
			assert.Zero(t, r.next("DEMO-83"))
		})
	}
}
