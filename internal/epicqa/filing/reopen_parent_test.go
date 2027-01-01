package filing_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The move is stored and the process stopped there: the retry reverts the parent.
func TestFile_ARetryRevertsTheParentOfAReopen(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	now.ParentTaskID = &r.epic.ID
	r.linkStarts(rd)
	r.found(old.Key, now)
	r.settles(rd, old.Key, owing(now))
	r.reads(owed(rd, now))
	r.tasks.EXPECT().ReopenDoneParent(mock.Anything, now).Return(nil).Once()
	r.delivers(rd, old.Key, now, nil)

	step, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}

// A failed revert holds nothing else: the other effects are done and it stays owed.
func TestFile_AFailedRevertOfTheParentHoldsNoOtherEffect(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	now.ParentTaskID = &r.epic.ID
	r.runsOwed(owed(rd, now))
	r.taskIs(now)
	r.tasks.EXPECT().ReopenDoneParent(mock.Anything, now).Return(errors.New("no answer")).Once()
	r.noted(now, nil)
	r.acks(rd, old.Key, model.EffectComment, true)
	r.audits(rd, old.Key, now)
	r.publishes(rd, old.Key, now)
	r.notifies(rd, old.Key, now)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}

// A subtask that no longer holds its parent open reverts none.
func TestFile_AFinishedOrParkedSubtaskRevertsNoParent(t *testing.T) {
	for _, status := range []string{taskmodel.StatusDone, taskmodel.StatusSomeday} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t)
			rd, old := r.again()
			now := r.reopenedBy(rd)
			now.ParentTaskID, now.Status = &r.epic.ID, status
			r.runsOwed(owed(rd, now))
			r.delivers(rd, old.Key, now, nil)

			_, err := r.filer.Link(t.Context(), rd.ID)
			require.NoError(t, err)
		})
	}
}
