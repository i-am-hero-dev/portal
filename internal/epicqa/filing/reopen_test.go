package filing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// again is a second round that says the defect of the done subtask is still open.
func (r *rig) again() (*model.Round, model.Finding) {
	old := finding(model.KindDefect, "empty-list")
	r.child.Finding, r.child.Status = old.Key, taskmodel.StatusDone
	rd := r.round(model.StateFound)
	rd.Number, rd.After, rd.Open = 2, 1, []model.Finding{old}
	rd.Rechecks = []model.Recheck{{Key: old.Key, State: model.RecheckOpen, Evidence: "still 0 rows"}}
	rd.Filings = []model.Filing{{Key: old.Key, Kind: old.Kind, State: model.FilingPending, Carried: true}}
	return rd, old
}

// reopenedBy is the child as the reopen of the round leaves it.
func (r *rig) reopenedBy(rd *model.Round) *taskmodel.Task {
	t := *r.child
	t.Status, t.StatusHistory = taskmodel.StatusTodo, make([]taskmodel.StatusChange, 2)
	t.QAReopens = []taskmodel.QAReopen{{Round: rd.ID, Moves: 1}}
	return &t
}

func (r *rig) noted(t *taskmodel.Task, err error) {
	r.notes.EXPECT().CreateWithID(mock.Anything, mock.Anything, t.ID.Hex(), mock.MatchedBy(func(body string) bool {
		return assert.Contains(r.t, body, "still 0 rows")
	}), taskmodel.CommentNote).Return(nil, err).Once()
}

func TestFile_AStillOpenDefectReopensItsSubtask(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	after := r.reopenedBy(rd)
	r.linkStarts(rd)
	r.found(old.Key, r.child)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	r.found(old.Key, r.child)
	r.rounds.EXPECT().Owe(mock.Anything, rd.ID, old.Key, r.child.ID).Return(true, nil).Once()
	r.tasks.EXPECT().ReopenForQA(mock.Anything, r.child.ID, rd.ID, 1).Return(after, nil).Once()
	r.settles(rd, old.Key, owing(after))
	r.reads(owed(rd, after))
	r.delivers(rd, old.Key, after, nil)

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// The move is stored and the rest was lost: the mark keeps a retry from moving again, also
// after a person finished the subtask, and the comment that is there is not written twice.
func TestFile_AReopenIsNotRepeated(t *testing.T) {
	for name, c := range map[string]struct {
		status  string
		comment error
	}{
		"the comment is missing":   {taskmodel.StatusTodo, nil},
		"the comment is there":     {taskmodel.StatusTodo, task.ErrCommentExists},
		"held by hand meanwhile":   {taskmodel.StatusHold, nil},
		"a person finished it too": {taskmodel.StatusDone, task.ErrCommentExists},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rd, old := r.again()
			now := r.reopenedBy(rd)
			now.Status = c.status
			if c.status == taskmodel.StatusHold {
				now.HeldFrom = taskmodel.StatusTodo
			}
			r.linkStarts(rd)
			r.found(old.Key, now)
			r.settles(rd, old.Key, owing(now))
			r.reads(owed(rd, now))
			r.delivers(rd, old.Key, now, c.comment)

			step, err := r.file(rd.ID)
			require.NoError(t, err)
			assert.Zero(t, step.Pending)
		})
	}
}

// A reopened subtask that was deleted before its comment was written has none to get: the
// record is filed, so it holds no round back.
func TestFile_ADeletedReopenedSubtaskIsFiled(t *testing.T) {
	for name, comment := range map[string]bool{"deleted before the look": false, "deleted while the comment is written": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rd, old := r.again()
			now := r.reopenedBy(rd)
			var answer error
			if comment {
				answer = task.ErrTaskNotFound
			} else {
				now.DeletedAt = &r.now
			}
			r.linkStarts(rd)
			r.found(old.Key, now)
			r.settles(rd, old.Key, owing(now))
			r.reads(owed(rd, now))
			r.delivers(rd, old.Key, now, answer)

			step, err := r.file(rd.ID)
			require.NoError(t, err)
			assert.Zero(t, step.Pending)
		})
	}
}

func TestFile_AReopenNotDoneIsCancelled(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	why := r.replaced(rd)
	r.found(old.Key, r.child)
	r.settles(rd, old.Key, cancelled(why))
	r.reads(moved(rd, old.Key))

	step, err := r.filer.Write(t.Context(), rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// The one move of the filing's own reopen is no change; a move after it is one.
func TestFile_ItsOwnReopenIsNoChange(t *testing.T) {
	r := newRig(t)
	rd, _ := r.again()
	after := r.reopenedBy(rd)
	r.unchanged(after)
	why, err := r.filer.Changed(t.Context(), rd)
	require.NoError(t, err)
	assert.Empty(t, why)

	after.StatusHistory = make([]taskmodel.StatusChange, 4) // done, and todo again
	r.reading(r.epic, after)
	why, err = r.filer.Changed(t.Context(), rd)
	require.NoError(t, err)
	assert.Equal(t, "the subtask DEMO-2 moved after the round", why)
}

// The task of a carried key is linked, not written again, whatever its status.
func TestFile_ACarriedKeyWithADestinationIsNotWrittenAgain(t *testing.T) {
	for _, status := range []string{taskmodel.StatusTodo, taskmodel.StatusCancelled} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t)
			rd, old := r.again()
			there := r.subtask(old.Key, status, 1)
			r.linkStarts(rd)
			r.found(old.Key, there)
			r.settles(rd, old.Key, toTask(there))
			r.reads(moved(rd, old.Key))

			step, err := r.file(rd.ID)
			require.NoError(t, err)
			assert.Zero(t, step.Pending)
		})
	}
}
