//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
)

// A real confirmed close over a carried defect: its filing moves the subtask back and leaves
// the epic done, and a later round opens it.
func TestConfirmedClose_TheFilingLeavesTheEpicDone(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	rd := r.again(defect)
	log := zap.NewNop()
	gated, err := tasksvc.New(tasksvc.Config{Storage: r.tasks, ProjectStorage: projectstore.NewMongoStorage(r.ses, log),
		Publisher: event.NewNoopPublisher(log), AuditService: auditstorage.NewMongoStorage(r.ses, log), Logger: log,
		EpicGate: &service.Gate{Records: r.rounds, Tasks: r.tasks}})
	require.NoError(t, err)
	r.move(r.epicNow(), taskmodel.StatusReview)
	done := taskmodel.StatusDone
	_, err = gated.Update(r.ctx, r.epic.ID.Hex(), &task.UpdateInput{Status: &done})
	var refused *task.QAFindingsError
	require.ErrorAs(t, err, &refused)

	_, err = gated.Update(r.ctx, r.epic.ID.Hex(), &task.UpdateInput{Status: &done, QAConfirm: refused.Blockers})
	require.NoError(t, err)
	_, err = r.file(rd.ID)
	require.NoError(t, err)

	assert.Equal(t, taskmodel.StatusTodo, r.now(bug).Status)
	assert.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	r.done(bug)
	_, err = r.file(r.again(defect).ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status, "a later round")
}
