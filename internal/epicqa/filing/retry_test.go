package filing_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var errStopped = errors.New("the process stopped before the record was written")

// losesRecord expects a Settle of key that fails with nothing written.
func (r *rig) losesRecord(rd *model.Round, key string, rec model.Filing) *mock.Call {
	return r.rounds.EXPECT().Settle(mock.Anything, rd.ID, key, &rec, r.now).Return(false, errStopped).Once()
}

// The fourth record is lost after its task was written: the retry links that task, and
// neither creates it again nor takes it for a change.
func testOwnSubtasksAfterAStop(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, twelve()...)
	r.linkStarts(rd)
	r.absent(keys(rd.Findings)...)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	// Ten that succeed make a batch, so it goes on to the eleventh.
	own := r.writes(rd, rd.Findings[:3]...)
	lost := r.subtask(rd.Findings[3].Key, taskmodel.StatusTodo, 0)
	r.creates(r.defectInput(rd, &rd.Findings[3]), lost)
	r.losesRecord(rd, rd.Findings[3].Key, toTask(lost))
	own = append(own, lost)
	own = append(own, r.writes(rd, rd.Findings[4:10]...)...)
	// Ten were tried, one of them unrecorded: a look comes before the eleventh task.
	r.unchanged(r.child)
	own = append(own, r.writes(rd, rd.Findings[10])...)
	r.reads(rd)
	_, err := r.file(rd.ID)
	require.ErrorIs(t, err, errStopped)

	linked := append(keys(rd.Findings[:3]), keys(rd.Findings[4:11])...)
	left := moved(rd, linked...)
	r.linkStarts(left)
	r.found(rd.Findings[3].Key, lost)
	r.settles(rd, rd.Findings[3].Key, toTask(lost))
	r.absent(rd.Findings[11].Key)
	last := moved(left, rd.Findings[3].Key)
	r.reads(last)
	r.reads(last)
	r.unchanged(append([]*taskmodel.Task{r.child}, own...)...)
	r.writes(rd, rd.Findings[11])
	r.reads(moved(rd, keys(rd.Findings)...))
	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// A lost answer of a write and a lost record: the retry links what was written, and each
// task and the question are written once. The epic has 29 questions.
func TestFile_ALostAnswerLinksWhatWasWritten(t *testing.T) {
	r := newRig(t)
	r.full(taskmodel.MaxQuestions - 1)
	defect, gap, idea := finding(model.KindDefect, "empty-list"), finding(model.KindGap, "who-edits"), finding(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defect, gap, idea)
	bug, wish := r.subtask(defect.Key, taskmodel.StatusTodo, 0), r.subtask(idea.Key, taskmodel.StatusSomeday, 0)
	asked := *r.epic
	asked.Questions = append(append([]taskmodel.Question(nil), r.epic.Questions...), taskmodel.Question{ID: "Q30", Gap: gap.Key})
	lost := errors.New("the answer of the database was lost")

	r.linkStarts(rd)
	r.absent(defect.Key, idea.Key)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	created := r.tasks.EXPECT().Create(mock.Anything, r.defectInput(rd, &defect)).Return(nil, lost).Once()
	r.losesRecord(rd, defect.Key, toTask(bug)).NotBefore(r.found(defect.Key, bug).NotBefore(created))
	r.epicIs(r.epic)
	added := r.tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, 29, filing.Question(rd, &gap, 30, r.now)).Return(true, nil).Once()
	r.losesRecord(rd, gap.Key, r.toQuestion("Q30")).NotBefore(added)
	created = r.tasks.EXPECT().Create(mock.Anything, r.ideaInput(rd, &idea)).Return(nil, lost).Once()
	r.losesRecord(rd, idea.Key, toTask(wish)).NotBefore(r.found(idea.Key, wish).NotBefore(created))
	r.reads(rd)
	_, err := r.file(rd.ID)
	require.ErrorIs(t, err, errStopped)

	r.reads(rd)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.epicIs(&asked)
	r.found(defect.Key, bug)
	r.settles(rd, defect.Key, toTask(bug))
	r.settles(rd, gap.Key, r.toQuestion("Q30"))
	r.found(idea.Key, wish)
	r.settles(rd, idea.Key, toTask(wish))
	r.reads(moved(rd, defect.Key, gap.Key, idea.Key))
	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// S12: the twelfth subtask was written and not linked, then a newer commit landed: the
// link step files it, the batch writes nothing and cancels the other eleven.
func TestFile_WhatExistsIsLinkedAlthoughTheEpicChanged(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, twelve()...)
	written := r.subtask(rd.Findings[11].Key, taskmodel.StatusTodo, 0)
	r.linkStarts(rd)
	r.absent(keys(rd.Findings[:11])...)
	r.found(written.Finding, written)
	r.settles(rd, written.Finding, toTask(written))
	left := moved(rd, written.Finding)
	r.reads(left)
	r.reads(left)
	r.reading(r.epic, r.child, written)
	r.merges(r.newerCommit(), r.child, written)
	why := "a newer commit of the epic, " + newer + ", landed after the round, which is about " + sha
	r.epicIs(r.epic)
	r.absent(keys(rd.Findings[:11])...)
	for _, key := range keys(rd.Findings[:11]) {
		r.settles(rd, key, cancelled(why))
	}
	r.reads(moved(rd, keys(rd.Findings)...))

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, why, step.Changed)
	assert.Zero(t, step.Pending)
}

// Records that fail every time do not keep the ones after them from being written: a batch
// writes ten that succeed.
func TestFile_FailingRecordsDoNotBlockTheRest(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, twelve()...)
	r.linkStarts(rd)
	r.absent(keys(rd.Findings)...)
	r.reads(rd)
	r.reads(rd)
	r.unchanged(r.child)
	taken := errx.Conflict("the task key DEMO-99 is already taken, try again for the next number")
	for i := range rd.Findings[:10] {
		r.tasks.EXPECT().Create(mock.Anything, r.defectInput(rd, &rd.Findings[i])).Return(nil, taken).Once()
		r.absent(rd.Findings[i].Key)
	}
	r.unchanged(r.child)              // ten were tried: a look before the eleventh
	r.writes(rd, rd.Findings[10:]...) // the ten that fail have no Settle: they stay pending

	step, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
	require.Equal(t, 12, step.Pending)
	r.reads(rd)
	_, err = r.filer.Write(t.Context(), rd.ID)
	require.ErrorIs(t, err, taken)
}
