package filing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The hub may have stopped before it marked the epic: the filing does it before the record of
// what exists is settled.
func TestLink_MarksTheEpicBeforeItFiles(t *testing.T) {
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	rd.MarkOwed = true
	written := r.subtask(defect.Key, taskmodel.StatusTodo, 0)
	marked := false
	r.filer.Mark = func(_ context.Context, got *model.Round) (bool, error) {
		marked = got.ID == rd.ID
		return false, nil
	}
	r.linkStarts(rd)
	r.found(defect.Key, written)
	r.settles(rd, defect.Key, toTask(written)).Run(func(mock.Arguments) { assert.True(t, marked) })
	r.reads(moved(rd, defect.Key))

	step, err := r.filer.Link(t.Context(), rd.ID)

	require.NoError(t, err)
	assert.Zero(t, step.Pending)
	assert.True(t, marked)
}

// Without the mark no record is settled, so the step is tried again with all of them.
func TestLink_NothingIsSettledWithoutTheMark(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, finding(model.KindDefect, "empty-list"))
	rd.MarkOwed = true
	r.filer.Mark = func(context.Context, *model.Round) (bool, error) { return true, errors.New("down") }
	r.reads(rd)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()

	_, err := r.filer.Link(t.Context(), rd.ID)

	require.ErrorContains(t, err, "down")
}

// The hub skipped the mark for an edit that was undone before the write: the epic moves
// before the defect is created.
func TestWrite_TheOwedMarkComesBeforeTheWrite(t *testing.T) {
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	rd.MarkOwed = true
	marked := false
	r.filer.Mark = func(context.Context, *model.Round) (bool, error) {
		marked = true
		return false, nil
	}
	r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "", nil }
	r.reads(rd)
	made := r.subtask(defect.Key, taskmodel.StatusTodo, 0)
	created := r.creates(r.defectInput(rd, &defect), made).Run(func(mock.Arguments) { assert.True(t, marked) })
	r.settles(rd, defect.Key, toTask(made)).NotBefore(created)
	done := moved(rd, defect.Key)
	done.MarkOwed = false
	r.reads(done)

	_, err := r.filer.Write(t.Context(), rd.ID)

	require.NoError(t, err)
}

// A mark that stays owed, or fails, lets nothing be written.
func TestWrite_NothingIsWrittenWhileTheMarkIsOwed(t *testing.T) {
	for name, fail := range map[string]error{"the epic changed again": nil, "the mark fails": errors.New("down")} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rd := r.round(model.StateFound, finding(model.KindDefect, "empty-list"))
			rd.MarkOwed = true
			r.filer.Mark = func(context.Context, *model.Round) (bool, error) { return true, fail }
			r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "", nil }
			r.reads(rd)

			_, err := r.filer.Write(t.Context(), rd.ID)

			assert.Error(t, err)
		})
	}
}

// The filing cancels the last record of a replaced round: the debt ends in the same step.
func TestWrite_TheDebtEndsWithTheLastRecord(t *testing.T) {
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	rd.MarkOwed = true
	var saw []int
	r.filer.Mark = func(_ context.Context, got *model.Round) (bool, error) {
		saw = append(saw, len(got.Pending()))
		return len(got.Pending()) > 0, nil
	}
	r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "a newer build", nil }
	r.reads(rd)
	r.epicIs(r.epic)
	r.absent(defect.Key)
	r.settles(rd, defect.Key, cancelled("a newer build"))
	after := moved(rd, defect.Key)
	r.reads(after)

	_, err := r.filer.Write(t.Context(), rd.ID)

	require.NoError(t, err)
	assert.Equal(t, []int{0}, saw)
}

// While the mark is owed Link settles nothing, also what exists: Write marks or cancels.
func TestLink_SettlesNothingWhileTheMarkIsOwed(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, finding(model.KindDefect, "empty-list"))
	rd.MarkOwed = true
	r.filer.Mark = func(context.Context, *model.Round) (bool, error) { return true, nil }
	r.reads(rd)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.reads(rd)

	step, err := r.filer.Link(t.Context(), rd.ID)

	require.NoError(t, err)
	assert.Equal(t, 1, step.Pending)
}
