package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

var (
	blocks = gateAnswer{blocks: true}
	free   = gateAnswer{}
)

func (r *epicRig) close(ctx context.Context, input task.UpdateInput) error {
	done := taskmodel.StatusDone
	input.Status = &done
	_, err := r.svc.Update(ctx, r.epic.Hex(), &input)
	return err
}

func completions(r *epicRig) (n int) {
	for _, e := range r.published.published {
		if e.EventType == "task.completed" {
			n++
		}
	}
	return n
}

// Without a confirmation nobody passes a finding, whatever other flag is set.
func TestEpicGate_RefusesEveryCloser(t *testing.T) {
	system := actor.Set(testCtx(), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"})
	why := "shipped by hand, the review is not needed"
	for name, tc := range map[string]struct {
		ctx context.Context
		in  task.UpdateInput
	}{
		"an agent":     {agentCtx(), task.UpdateInput{Checkoff: true}},
		"auto-merge":   {system, task.UpdateInput{}},
		"a person":     {testCtx(), task.UpdateInput{CloseWithOpenSubtasks: true}},
		"direct close": {testCtx(), task.UpdateInput{CloseDirect: true, Reason: &why}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, blocks)
			err := r.close(tc.ctx, tc.in)
			var found *task.QAFindingsError
			require.ErrorAs(t, err, &found)
			assert.Equal(t, 409, errx.HTTPStatus(err))
			assert.Contains(t, err.Error(), "lost-answer (round 2)")
			assert.Equal(t, taskmodel.StatusReview, r.status(r.epic))
		})
	}
	t.Run("auto-complete", func(t *testing.T) {
		r := newEpicRig(t, blocks)
		require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
		assert.Equal(t, taskmodel.StatusReview, r.status(r.epic))
	})
}

func TestEpicGate_AFailedReadRefuses(t *testing.T) {
	broken := gateAnswer{err: errors.New("no answer")}
	r := newEpicRig(t, broken)
	require.Error(t, r.close(testCtx(), task.UpdateInput{}))
	require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
	assert.Equal(t, taskmodel.StatusReview, r.status(r.epic))
}

// What blocks only at the second look takes the close back before anything announces it.
func TestEpicGate_SecondLookReverses(t *testing.T) {
	for name, second := range map[string]gateAnswer{"blocks": blocks, "cannot be read": {err: errors.New("no answer")}} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, free, second)
			require.Error(t, r.close(testCtx(), task.UpdateInput{}))
			assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
			history := r.tasks[r.epic].StatusHistory
			assert.Equal(t, ReasonQABlocks, history[len(history)-1].Reason)
			assert.Zero(t, completions(r))
		})
		t.Run("auto-complete "+name, func(t *testing.T) {
			r := newEpicRig(t, free, second)
			require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
			assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
		})
	}
}

func TestEpicGate_ACloseThatStaysIsAnnounced(t *testing.T) {
	r := newEpicRig(t, free)
	require.NoError(t, r.close(testCtx(), task.UpdateInput{}))
	assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
	assert.Equal(t, 1, completions(r))
}

// A later close went through a reopen: it is not the one that the second look judged.
func TestEpicGate_ALaterCloseStays(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{blocks: true, before: func() {
		r.change(r.epic, func(t *taskmodel.Task) {
			t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{To: "in_progress"}, taskmodel.StatusChange{To: "done"})
		})
	}})
	require.Error(t, r.close(testCtx(), task.UpdateInput{}))
	assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
	assert.Zero(t, completions(r), "the refused close announces nothing of the later one")
}

// An edit in between does not keep a blocked epic done, and a parent that completed over
// it is opened again.
func TestEpicGate_AnEditDoesNotKeepItDone(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{blocks: true, before: func() {
		r.change(r.epic, func(t *taskmodel.Task) { t.Title, t.Rev = "Edited", t.Rev+1 })
		r.change(r.parent, func(t *taskmodel.Task) { t.Status = taskmodel.StatusDone })
	}})
	r.change(r.epic, func(t *taskmodel.Task) { t.ParentTaskID = &r.parent })
	require.Error(t, r.close(testCtx(), task.UpdateInput{}))
	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
	assert.Equal(t, "Edited", r.tasks[r.epic].Title)
}

// The defect's subtask closed again while the epic was still done, so its own
// auto-complete found nothing to do: the reversal looks once more, and a close it stores
// in the same call is the answer of the call.
func TestEpicGate_ADefectThatClosedAgainIsNotLost(t *testing.T) {
	for name, second := range map[string]gateAnswer{"blocked": blocks, "unread": {err: errors.New("no answer")}} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, free, second, free)
			require.NoError(t, r.close(testCtx(), task.UpdateInput{}))
			assert.Equal(t, 1, completions(r))
			assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
			history := r.tasks[r.epic].StatusHistory
			assert.Equal(t, taskmodel.ReasonAutoComplete, history[len(history)-1].Reason)
		})
	}
}

// A gate that answers "free" and "blocked" by turns does not make it go round.
func TestEpicGate_ItLooksAgainOnce(t *testing.T) {
	r := newEpicRig(t, free, blocks, free, free, blocks, free)
	require.Error(t, r.close(testCtx(), task.UpdateInput{}))
	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
}
