//go:build integration

package storage_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// S3: everything was written and nothing linked, as after a stop between a write and its
// record; the epic had 29 questions, so the gap is the 30th.
func TestFile_ACrashAfterEachWrite(t *testing.T) {
	r := newFilerRig(t)
	r.fill(taskmodel.MaxQuestions - 1)
	defect, gap, idea := found(model.KindDefect, "empty-list"), found(model.KindGap, "who-edits"), found(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defect, gap, idea)
	project := r.epic.ProjectID.Hex()
	bug := r.create(&task.CreateInput{ProjectID: project, ParentTaskID: r.epic.ID.Hex(), Title: "QA", Code: task.ByCode{Finding: defect.Key}})
	wish := r.create(&task.CreateInput{ProjectID: project, Title: "QA idea", Code: task.ByCode{Finding: idea.Key, Someday: true}})
	r.ask(taskmodel.MaxQuestions, gap.Key)

	for range 2 { // the second run finds nothing to do
		step, err := r.file(rd.ID)
		require.NoError(t, err)
		assert.Zero(t, step.Pending)
	}
	got := r.stored(rd.ID)
	assert.Equal(t, map[string]string{defect.Key: model.FilingFiled, gap.Key: model.FilingFiled, idea.Key: model.FilingFiled}, states(got))
	assert.Equal(t, bug.ID, *got.Filings[0].TaskID)
	assert.Equal(t, fmt.Sprintf("Q%d", taskmodel.MaxQuestions), got.Filings[1].QuestionID)
	assert.Equal(t, r.epic.ID, *got.Filings[1].EpicID)
	assert.Equal(t, wish.ID, *got.Filings[2].TaskID)
	assert.Len(t, r.defects(), 1)
	assert.Len(t, r.epicNow().Questions, taskmodel.MaxQuestions)
	_, err := r.svc.Create(r.ctx, &task.CreateInput{ProjectID: project, Title: "Again", Code: task.ByCode{Finding: idea.Key}})
	require.ErrorContains(t, err, "this QA finding has a task already", "the index allows no second task of a finding")
	require.NotContains(t, err.Error(), "next number")
}

// The same after the epic changed: the one that was written is linked, the other eleven
// are cancelled and no task is created.
func TestFile_ACrashThenAChangedEpic(t *testing.T) {
	r := newFilerRig(t)
	var all []model.Finding
	for i := range 12 {
		all = append(all, found(model.KindDefect, fmt.Sprintf("defect-%02d", i+1)))
	}
	rd := r.round(model.StateFound, all...)
	written := r.create(&task.CreateInput{ProjectID: r.epic.ProjectID.Hex(), ParentTaskID: r.epic.ID.Hex(), Title: "QA", Code: task.ByCode{Finding: all[11].Key}})
	r.move(r.child, taskmodel.StatusCancelled)

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, step.Changed)
	assert.Zero(t, step.Pending)
	got := r.stored(rd.ID)
	assert.Equal(t, model.FilingCancelled, got.Filings[0].State)
	assert.Equal(t, step.Changed, got.Filings[0].Reason)
	assert.Equal(t, model.FilingFiled, got.Filings[11].State)
	assert.Equal(t, written.ID, *got.Filings[11].TaskID)
	assert.Len(t, r.defects(), 1, "no task is created")
}

// S15: another tenant's task with the same key is not this tenant's; a duplicate of the
// task number is an error and the record waits.
func TestFile_OnlyTheSameTenantAndKey(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	bob, theirs := r.project("bob", "Price list")
	_, err := r.svc.Create(bob, &task.CreateInput{ProjectID: theirs.ProjectID.Hex(), Title: "QA", Code: task.ByCode{Finding: defect.Key}})
	require.NoError(t, err)
	rd := r.round(model.StateFound, defect)
	// A task about another finding has the number that the next task gets.
	n := r.child.Number + 1
	taken := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: r.epic.ProjectID, Number: n, Key: fmt.Sprintf("DEMO-%d", n),
		Title: "QA", Status: taskmodel.StatusTodo, Finding: found(model.KindDefect, "another").Key}
	require.NoError(t, r.tasks.Create(r.ctx, taken))

	_, err = r.file(rd.ID)
	require.ErrorContains(t, err, taken.Key+" is already taken", "refused by the index of the number")
	assert.Equal(t, map[string]string{defect.Key: model.FilingPending}, states(r.stored(rd.ID)))
	assert.Nil(t, r.stored(rd.ID).Filings[0].TaskID)
	_, err = r.file(rd.ID)
	require.NoError(t, err)
	mine, err := r.tasks.FindByFinding(r.ctx, defect.Key)
	require.NoError(t, err)
	assert.Equal(t, "alice", mine.TenantID)
	assert.NotEqual(t, taken.ID, mine.ID)
	assert.Equal(t, mine.ID, *r.stored(rd.ID).Filings[0].TaskID)
}

// S16: the epic is deleted after a subtask was written: that one is linked, the rest
// cancelled.
func TestFile_ADeletedEpic(t *testing.T) {
	r := newFilerRig(t)
	defect, gap, idea := found(model.KindDefect, "empty-list"), found(model.KindGap, "who-edits"), found(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defect, gap, idea)
	written := r.create(&task.CreateInput{ProjectID: r.epic.ProjectID.Hex(), ParentTaskID: r.epic.ID.Hex(), Title: "QA", Code: task.ByCode{Finding: defect.Key}})
	require.NoError(t, r.tasks.SoftDelete(r.ctx, r.epic.ID))

	_, err := r.file(rd.ID)
	require.NoError(t, err)
	got := r.stored(rd.ID)
	assert.Equal(t, map[string]string{defect.Key: model.FilingFiled, gap.Key: model.FilingCancelled, idea.Key: model.FilingCancelled}, states(got))
	assert.Equal(t, written.ID, *got.Filings[0].TaskID)
	assert.Equal(t, filing.ReasonEpicDeleted, got.Filings[1].Reason)
	assert.Equal(t, filing.ReasonEpicDeleted, got.Filings[2].Reason)
	_, err = r.tasks.FindByFinding(r.ctx, idea.Key)
	require.ErrorIs(t, err, task.ErrTaskNotFound, "nothing created")
}

// S2: a passed round files its idea and stays passed.
func TestFile_APassedRoundFilesItsIdeas(t *testing.T) {
	r := newFilerRig(t)
	idea := found(model.KindBeyond, "export")
	rd := r.round(model.StatePassed, idea)

	_, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Empty(t, r.defects(), "no new subtask")
	_, err = r.tasks.FindByFinding(r.ctx, idea.Key)
	require.NoError(t, err)
	got := r.stored(rd.ID)
	assert.Equal(t, model.StatePassed, got.State)
	assert.Equal(t, model.FilingFiled, got.Filings[0].State)
}
