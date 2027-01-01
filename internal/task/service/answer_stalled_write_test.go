package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// stall has the next write wait for the end of its limit; no resend of that write gets through
// either, every other one does. meanwhile runs after the stall.
func (r *epicRig) stall(meanwhile func()) { r.stallOf(bson.NilObjectID, meanwhile) }

// stallOf is stall for the next write of one task; a zero id is any task.
func (r *epicRig) stallOf(of bson.ObjectID, meanwhile func()) {
	var lost bson.ObjectID
	r.writing = func(ctx context.Context, w *taskmodel.Task) error {
		if lost.IsZero() && !of.IsZero() && w.ID != of {
			return nil
		}
		id := w.Writes[len(w.Writes)-1]
		if lost.IsZero() {
			lost = id
			<-ctx.Done()
			if meanwhile != nil {
				meanwhile()
			}
		}
		if id == lost {
			return errors.New("no answer")
		}
		return nil
	}
}

// The write that reopens an unconfirmed close is lost at its limit, and storage is well after it.
func TestAutoComplete_AStalledReopenIsTriedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, ctx, _ := expiring(t, gateAnswer{})
		r.afterDone(func() { r.open(); r.stall(nil) })

		_ = r.svc.checkParentAutoComplete(ctx, r.epic)

		assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
	})
}

// The same for the write that takes back a close which the second look refused.
func TestAutoComplete_AStalledTakeBackIsTriedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r *epicRig
		r, ctx, _ := expiring(t, gateAnswer{}, gateAnswer{before: func() { r.stall(nil) }, blocks: true})

		_ = r.svc.checkParentAutoComplete(ctx, r.epic)

		assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
	})
}

// A close made while the first try stalled is not undone by the next one.
func TestAutoComplete_ACloseDuringTheStallStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, ctx, _ := expiring(t, gateAnswer{})
		r.afterDone(func() {
			r.open()
			r.stall(func() {
				r.change(r.epic, func(x *taskmodel.Task) {
					x.StatusHistory = append(x.StatusHistory, taskmodel.StatusChange{To: x.Status})
				})
			})
		})

		_ = r.svc.checkParentAutoComplete(ctx, r.epic)

		assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
	})
}
