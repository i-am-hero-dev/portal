//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing/mocks"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A worker that had passed the check writes its task after another one cancelled the record:
// the record stays cancelled, and the next round links the task by its key.
func TestFile_ALateDestinationIsLinkedByTheNextRound(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	old := r.round(model.StateFound, defect)
	store := r.filer.Tasks
	tasks := mocks.NewTasks(t) // passes to the real stores
	r.filer.Tasks = tasks
	tasks.EXPECT().FindByFinding(mock.Anything, mock.Anything).RunAndReturn(store.FindByFinding)
	tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).RunAndReturn(store.FindByIDWithDeleted)
	tasks.EXPECT().Create(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error) {
			r.move(r.child, taskmodel.StatusCancelled)
			_, err := r.file(old.ID) // the other worker
			require.NoError(t, err)
			return store.Create(ctx, in)
		}).Once()

	_, err := r.file(old.ID)
	require.NoError(t, err)
	require.Equal(t, model.FilingCancelled, states(r.stored(old.ID))[defect.Key])
	require.Len(t, r.defects(), 1)

	next := r.again(defect)
	_, err = r.file(next.ID)
	require.NoError(t, err)
	got := r.stored(next.ID).Filings[0]
	assert.Equal(t, model.FilingFiled, got.State)
	assert.Equal(t, r.defects()[0].ID, *got.TaskID)
	assert.Len(t, r.defects(), 1)
	assert.Equal(t, model.FilingCancelled, states(r.stored(old.ID))[defect.Key])
}

// The same key waits in a newer round: a late retry of the old one moves nothing.
func TestStore_AnOldRetryLeavesTheNewerRecord(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	old := r.round(model.StateFound, defect)
	ok, err := r.rounds.Settle(r.ctx, old.ID, defect.Key, &model.Filing{State: model.FilingCancelled, Reason: "replaced"}, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	next := r.again(defect)

	ok, err = r.rounds.Settle(r.ctx, old.ID, defect.Key, &model.Filing{State: model.FilingFiled, TaskID: &r.child.ID}, utc.Now())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, model.FilingCancelled, states(r.stored(old.ID))[defect.Key])
	assert.Equal(t, model.FilingPending, states(r.stored(next.ID))[defect.Key])
}
