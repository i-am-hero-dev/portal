package filing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/project"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// refusedCreate runs the Write of one defect whose create fails with err although its task
// is there, deleted.
func refusedCreate(t *testing.T, err error, want func(made *taskmodel.Task) model.Filing) {
	t.Helper()
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	gone := utc.Now()
	made := r.subtask(defect.Key, taskmodel.StatusTodo, 0)
	made.DeletedAt = &gone
	r.reads(rd)
	r.unchanged(r.child)
	r.tasks.EXPECT().Create(mock.Anything, mock.Anything).Return(nil, err).Once()
	r.found(defect.Key, made)
	r.settles(rd, defect.Key, want(made))
	r.reads(moved(rd, defect.Key))

	step, werr := r.filer.Write(t.Context(), rd.ID)
	require.NoError(t, werr)
	assert.Zero(t, step.Pending)
}

// The reply of the create was lost and the owner deleted the task before the retry.
func TestFile_ADeletedTaskKeepsItsRecord(t *testing.T) {
	refusedCreate(t, errx.Conflict("the key of the finding is taken"), toTask)
}

func TestFile_ADeletedProjectCancels(t *testing.T) {
	refusedCreate(t, project.ErrProjectNotFound, func(*taskmodel.Task) model.Filing {
		return cancelled(filing.ReasonProjectDeleted)
	})
}

// Twelve defects, the first record is lost and a newer commit lands during the ten tries: the
// look before the eleventh cancels the rest and links the unrecorded task.
func TestFile_AChangeAfterALostRecordStopsAtTen(t *testing.T) {
	r := newRig(t)
	rd := r.round(model.StateFound, twelve()...)
	r.reads(rd)
	r.unchanged(r.child)
	lost := r.subtask(rd.Findings[0].Key, taskmodel.StatusTodo, 0)
	r.creates(r.defectInput(rd, &rd.Findings[0]), lost)
	r.losesRecord(rd, rd.Findings[0].Key, toTask(lost))
	made := append([]*taskmodel.Task{lost}, r.writes(rd, rd.Findings[1:10]...)...)
	subs := append([]*taskmodel.Task{r.child}, made...)
	r.reading(r.epic, subs...)
	r.merges(r.newerCommit(), subs...)
	why := "a newer commit of the epic, " + newer + ", landed after the round, which is about " + sha
	r.epicIs(r.epic)
	for i, one := range made {
		r.found(rd.Findings[i].Key, one)
		r.settles(rd, rd.Findings[i].Key, toTask(one))
	}
	r.absent(keys(rd.Findings[10:])...)
	r.settles(rd, rd.Findings[10].Key, cancelled(why))
	r.settles(rd, rd.Findings[11].Key, cancelled(why))
	r.reads(moved(rd, keys(rd.Findings)...))

	step, err := r.filer.Write(t.Context(), rd.ID) // no eleventh Create
	require.NoError(t, err)
	assert.Equal(t, why, step.Changed)
}
