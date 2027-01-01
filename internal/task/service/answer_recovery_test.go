package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
)

// expiring is an epic under review with a done subtask, and a caller whose limit expire ends.
func expiring(t *testing.T, answers ...gateAnswer) (r *epicRig, ctx context.Context, expire context.CancelFunc) {
	r = newEpicRig(t, answers...)
	ctx, expire = context.WithTimeout(answerby.With(testCtx()), time.Minute)
	t.Cleanup(expire)
	return r, ctx, expire
}

// afterDone runs then once, right after the epic is stored done.
func (r *epicRig) afterDone(then func()) {
	r.stored = func(w *taskmodel.Task) {
		if w.ID == r.epic && w.Status == taskmodel.StatusDone {
			r.stored = nil
			then()
		}
	}
}

// open makes the subtask open again, as a sibling does right after the count.
func (r *epicRig) open() {
	r.change(r.sub, func(x *taskmodel.Task) { x.Status = taskmodel.StatusTodo })
}

// The limit ends right after the close is stored over a subtask that opened: the epic opens
// again, and so does the done task above it, whose history is its own.
func TestAutoComplete_ALimitPastTheCloseStillReopens(t *testing.T) {
	r, ctx, expire := expiring(t, gateAnswer{})
	r.change(r.epic, func(x *taskmodel.Task) { x.ParentTaskID = &r.parent })
	r.afterDone(func() {
		r.open()
		r.change(r.parent, func(x *taskmodel.Task) {
			x.Status, x.StatusHistory = taskmodel.StatusDone, make([]taskmodel.StatusChange, 5)
		})
		expire()
	})

	_ = r.svc.checkParentAutoComplete(ctx, r.epic)

	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
}

// A close that nothing stands against is kept, although the limit ended after it.
func TestAutoComplete_ALimitPastAValidCloseKeepsIt(t *testing.T) {
	r, ctx, expire := expiring(t, gateAnswer{})
	r.afterDone(expire)

	_ = r.svc.checkParentAutoComplete(ctx, r.epic)

	assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
}

// The limit ends during the second look: the close is taken back all the same.
func TestAutoComplete_ASecondCheckPastTheLimitTakesBack(t *testing.T) {
	var expire context.CancelFunc
	r, ctx, cancel := expiring(t, gateAnswer{}, gateAnswer{before: func() { expire() }, blocks: true})
	expire = cancel

	_ = r.svc.checkParentAutoComplete(ctx, r.epic)

	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
}

// A close made after the unconfirmed one is not undone.
func TestAutoComplete_ALaterCloseStands(t *testing.T) {
	r, ctx, expire := expiring(t, gateAnswer{})
	r.afterDone(func() {
		r.open()
		r.change(r.epic, func(x *taskmodel.Task) {
			x.StatusHistory = append(x.StatusHistory, taskmodel.StatusChange{To: x.Status})
		})
		expire()
	})

	_ = r.svc.checkParentAutoComplete(ctx, r.epic)

	assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
}
