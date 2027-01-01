package service

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// The recount stalls to its limit and the next try finds nothing open: the close stands, and
// what follows it does not run on the limit that ran out.
func TestAutoComplete_AStalledRecountKeepsAValidClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, ctx, _ := expiring(t, gateAnswer{})
		r.afterDone(func() { // the recount, not the count before the close
			r.counting = func(ctx context.Context) error {
				r.counting = nil
				<-ctx.Done()
				return ctx.Err()
			}
		})

		require.NoError(t, r.svc.checkParentAutoComplete(ctx, r.epic))

		assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
		assert.Len(t, r.tasks[r.epic].StatusHistory, 1, "not taken back and closed again")
	})
}

// The parent that a sibling completed over the refused close reopens although its write stalls.
func TestAutoComplete_AStalledParentAfterATakeBackIsTriedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r *epicRig
		r, ctx, _ := expiring(t, gateAnswer{}, gateAnswer{blocks: true, before: func() {
			r.change(r.parent, func(x *taskmodel.Task) { x.Status = taskmodel.StatusDone })
			r.stallOf(r.parent, nil)
		}})
		r.change(r.epic, func(x *taskmodel.Task) { x.ParentTaskID = &r.parent })

		_ = r.svc.checkParentAutoComplete(ctx, r.epic)

		assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
	})
}

// A close made while the take back stalled is not undone.
func TestAutoComplete_ACloseDuringAStalledTakeBackStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r *epicRig
		r, ctx, _ := expiring(t, gateAnswer{}, gateAnswer{blocks: true, before: func() {
			r.stall(func() {
				r.change(r.epic, func(x *taskmodel.Task) {
					x.StatusHistory = append(x.StatusHistory, taskmodel.StatusChange{To: x.Status})
				})
			})
		}})

		_ = r.svc.checkParentAutoComplete(ctx, r.epic)

		assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
	})
}

// The second repair of the parent, after the mark is stored, is tried anew as well.
func TestMarkQARound_AStalledSecondRepairIsTriedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, ctx, _ := expiring(t, gateAnswer{})
		r.change(r.epic, func(x *taskmodel.Task) { x.Status, x.ParentTaskID = taskmodel.StatusDone, &r.parent })
		r.stored = func(w *taskmodel.Task) { // a sibling completes the parent as the mark is stored
			if w.ID == r.epic {
				r.stored = nil
				r.change(r.parent, func(x *taskmodel.Task) { x.Status = taskmodel.StatusDone })
				r.stallOf(r.parent, nil)
			}
		}
		yes := func(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

		_, err := r.svc.MarkQARound(ctx, r.epic, bson.NewObjectID(), yes)
		require.NoError(t, err)
		time.Sleep(2 * time.Minute)
		synctest.Wait()

		assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
	})
}
