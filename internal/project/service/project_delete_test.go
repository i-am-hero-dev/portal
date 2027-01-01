package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
)

type recordingHook struct {
	ids []bson.ObjectID
	err error
}

func (h *recordingHook) OnProjectDeleted(_ context.Context, id bson.ObjectID) error {
	h.ids = append(h.ids, id)
	return h.err
}

// A delete hook runs with the project's id; one that fails does not undo the
// delete or stop the next hook.
func TestService_Delete_RunsHooksAndSurvivesTheirFailure(t *testing.T) {
	svc := newTestService(t, &mockStorage{}, &mockPublisher{})
	failing, after := &recordingHook{err: errors.New("down")}, &recordingHook{}
	svc.AddDeleteHook(failing)
	svc.AddDeleteHook(after)

	oid := bson.NewObjectID()
	require.NoError(t, svc.Delete(tenantCtx("test-tenant"), oid.Hex()))
	assert.Equal(t, []bson.ObjectID{oid}, failing.ids)
	assert.Equal(t, []bson.ObjectID{oid}, after.ids)
}

// projectTasks records what happened to the tasks of a project.
type projectTasks struct {
	mockTaskStorage
	err     error
	deleted []bson.ObjectID
}

func (p *projectTasks) SoftDeleteByProject(_ context.Context, id bson.ObjectID) error {
	p.deleted = append(p.deleted, id)
	return p.err
}

// The project stays when its tasks could not be deleted, so deleting it again
// is possible; for a project that is gone already it clears what was left.
func TestService_Delete_TasksGoBeforeTheProject(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		tasksErr  error
		afterErr  error
		deletedAt *time.Time
		wantTasks int
		wantGone  int
		wantErr   bool
	}{
		"deleted":      {wantTasks: 2, wantGone: 1}, // once more after the project
		"tasks fail":   {tasksErr: errors.New("down"), wantTasks: 1, wantErr: true},
		"second fails": {afterErr: errors.New("down"), wantTasks: 2, wantGone: 1},
		"already gone": {deletedAt: &now, wantTasks: 1, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			tasks, hook, gone := &projectTasks{err: tc.tasksErr}, &recordingHook{}, 0
			store := &mockStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
				return &model.Project{ID: id, DeletedAt: tc.deletedAt}, nil
			}, softDeleteFn: func(context.Context, bson.ObjectID) error {
				assert.Len(t, tasks.deleted, 1, "the tasks went first")
				tasks.err = tc.afterErr
				gone++
				return nil
			}}
			svc, err := service.New(service.Config{Storage: store, TaskStorage: tasks, Logger: zap.NewNop(), Publisher: &mockPublisher{}, BillingChecker: &mockBillingChecker{}})
			require.NoError(t, err)
			svc.AddDeleteHook(hook)
			err = svc.Delete(tenantCtx("test-tenant"), bson.NewObjectID().Hex())
			assert.Equal(t, tc.wantErr, err != nil)
			assert.Len(t, tasks.deleted, tc.wantTasks)
			assert.Equal(t, tc.wantGone, gone)
			assert.Len(t, hook.ids, tc.wantGone)
		})
	}
}
