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

// The first wait of a back ends within a look, and the last one a second before it, which that look
// does not see yet. It is free since the last one: only the next look tells it.
func TestWake_ABackWithTwoWaitsIsToldOnce(t *testing.T) {
	held := func(r *freedRig, k *taskmodel.Task) {
		r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusTodo, "heldLog": bson.A{taskmodel.HeldChange{At: r.at()}}})
	}
	freed := func(r *freedRig, k *taskmodel.Task) {
		r.change(k, bson.M{"status": taskmodel.StatusTodo, "heldLog": append(r.task(k).HeldLog, taskmodel.HeldChange{At: r.at(), Ended: true})})
	}
	dated := func(r *freedRig, k, _ *taskmodel.Task) {
		r.change(k, bson.M{"deferUntil": r.at().Add(30 * time.Second)})
	}
	depends := func(r *freedRig, k, dep *taskmodel.Task) {
		r.change(k, bson.M{"dependsOn": []bson.ObjectID{dep.ID}})
	}
	closes := func(r *freedRig, _, dep *taskmodel.Task) { r.closes(dep) }
	type step func(r *freedRig, k, dep *taskmodel.Task)
	for name, tc := range map[string]struct{ waits, first, last step }{
		"its date, then its dependency": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) { dated(r, k, dep); depends(r, k, dep) },
			last:  closes,
		},
		"its dependency, then its hold": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) { depends(r, k, dep); held(r, k) },
			first: closes,
			last:  func(r *freedRig, k, _ *taskmodel.Task) { freed(r, k) },
		},
		"its date, then its hold": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) { dated(r, k, dep); held(r, k) },
			last:  func(r *freedRig, k, _ *taskmodel.Task) { freed(r, k) },
		},
		"its date, then its subtask": {
			waits: func(r *freedRig, k, dep *taskmodel.Task) {
				dated(r, k, dep)
				r.change(dep, bson.M{"parentTaskID": k.ID})
			},
			last: closes,
		},
		"its dependency, then a newer back": {
			waits: depends,
			first: closes,
			last:  func(r *freedRig, k, _ *taskmodel.Task) { r.says(k, taskmodel.ReviewBack, r.at()) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k := r.back("DEMO-81", "")
			r.skip += freedLater
			require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
			dep := r.put("DEMO-90", taskmodel.StatusInProgress, "", nil)
			r.change(k, bson.M{"status": taskmodel.StatusTodo})
			tc.waits(r, k, dep)
			r.review("DEMO-82")
			r.skip += time.Minute
			if tc.first != nil {
				tc.first(r, k, dep)
			}
			r.skip += freedLater
			tc.last(r, k, dep)
			r.skip += time.Second
			assert.Equal(t, []int{0, 1, 0}, []int{canStart(r.look(), "DEMO-81"), r.next("DEMO-83"), r.next("DEMO-84")})
		})
	}
}
