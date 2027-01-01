package filing_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// full gives the epic n questions.
func (r *rig) full(n int) {
	for i := range n {
		r.epic.Questions = append(r.epic.Questions, taskmodel.Question{ID: fmt.Sprintf("Q%d", i+1), Gap: fmt.Sprintf("old-%d", i)})
	}
	r.epic.QuestionSeq = n
}

// S9: an epic with 30 questions: the gap can never be asked, the defect is filed.
func TestFile_ADestinationThatCanNeverBeWritten(t *testing.T) {
	r := newRig(t)
	r.full(taskmodel.MaxQuestions)
	gap, defect := finding(model.KindGap, "who-edits"), finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, gap, defect)
	r.linkStarts(rd)
	r.settles(rd, gap.Key, cancelled(filing.ReasonQuestionsFull))
	r.absent(defect.Key)
	r.reads(moved(rd, gap.Key))
	r.reads(moved(rd, gap.Key))
	r.unchanged(r.child)
	r.writes(rd, defect)
	r.reads(moved(rd, gap.Key, defect.Key))

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// S16: the epic is deleted: a subtask that was written is filed, the rest cancelled.
func TestFile_ADeletedEpic(t *testing.T) {
	r := newRig(t)
	defect, gap, idea := finding(model.KindDefect, "empty-list"), finding(model.KindGap, "who-edits"), finding(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defect, gap, idea)
	gone := utc.Now()
	r.epic.DeletedAt = &gone
	written := r.subtask(defect.Key, taskmodel.StatusTodo, 0)
	r.linkStarts(rd)
	r.found(defect.Key, written)
	r.settles(rd, defect.Key, toTask(written))
	r.settles(rd, gap.Key, cancelled(filing.ReasonEpicDeleted))
	r.absent(idea.Key)
	r.settles(rd, idea.Key, cancelled(filing.ReasonEpicDeleted))
	r.reads(moved(rd, defect.Key, gap.Key, idea.Key))

	step, err := r.file(rd.ID) // nothing is created: the mock has no Create
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// S17: the epic cannot be read at the first try; nothing is cancelled and the defect is
// filed once.
func TestFile_AReadFailsForAMoment(t *testing.T) {
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	away := errors.New("the database is away")
	r.reads(rd)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).Return(nil, away).Once()
	_, err := r.file(rd.ID) // no Settle is expected: the record stays pending
	require.ErrorIs(t, err, away)

	r.linkStarts(rd)
	r.absent(defect.Key)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	r.writes(rd, defect)
	r.reads(moved(rd, defect.Key))
	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}
