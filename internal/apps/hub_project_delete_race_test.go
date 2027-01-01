package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/project/model"
	projsvc "iamhero.dev/internal/project/service"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// No live task is left in a deleted project, whichever write comes first. The
// two services run over mocks that keep the one project and its tasks.
func TestCreateTask_WhileItsProjectIsDeleted(t *testing.T) {
	for name, tc := range map[string]struct{ deleteFirst, deleteAfterStore bool }{
		"the project is deleted before the task is stored":             {deleteFirst: true},
		"the task is stored after the tasks and before the project":    {},
		"the project is deleted between the store and the second read": {deleteAfterStore: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, log := tenant.Set(t.Context(), "alice"), zap.NewNop()
			p := model.Project{ID: bson.NewObjectID(), TenantID: "alice", Name: "Demo", Key: "DEMO"}
			var deletion, creation func() error
			run := func(on bool, f *func() error) {
				if on {
					assert.NoError(t, (*f)())
				}
			}
			stored, live := map[bson.ObjectID]bool{}, map[bson.ObjectID]bool{}
			projects, tasks := projectmocks.NewStorage(t), taskmocks.NewStorage(t)
			projects.EXPECT().FindByID(inTenant("alice"), p.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Project, error) {
				c := p
				return &c, nil
			})
			tasks.EXPECT().NextNumber(inTenant("alice"), p.ID).Return(int64(1), nil)
			projects.EXPECT().SoftDelete(inTenant("alice"), p.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
				run(!tc.deleteFirst && !tc.deleteAfterStore, &creation)
				now := utc.Now()
				p.DeletedAt = &now
				return nil
			})
			late := mock.MatchedBy(func(row *taskmodel.Task) bool {
				return row.ProjectID == p.ID && row.TenantID == "alice" && row.Title == "late"
			})
			tasks.EXPECT().Create(inTenant("alice"), late).RunAndReturn(func(_ context.Context, row *taskmodel.Task) error {
				run(tc.deleteFirst, &deletion)
				row.ID = bson.NewObjectID()
				stored[row.ID], live[row.ID] = true, true
				run(tc.deleteAfterStore, &deletion)
				return nil
			})
			tasks.EXPECT().SoftDeleteByProject(inTenant("alice"), p.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
				clear(live)
				return nil
			})
			isStored := mock.MatchedBy(func(id bson.ObjectID) bool { return stored[id] })
			tasks.EXPECT().SoftDelete(inTenant("alice"), isStored).RunAndReturn(func(_ context.Context, id bson.ObjectID) error {
				if !live[id] {
					return task.ErrTaskNotFound // as the storage answers for a deleted one
				}
				delete(live, id)
				return nil
			}).Maybe()

			publisher := event.NewNoopPublisher(log)
			taskSvc, err := tasksvc.New(tasksvc.Config{Storage: tasks, ProjectStorage: projects, AuditService: audit.NewNoOpService(), Publisher: publisher, Logger: log})
			require.NoError(t, err)
			projSvc, err := projsvc.New(projsvc.Config{Storage: projects, TaskStorage: tasks, Logger: log, Publisher: publisher, BillingChecker: projectmocks.NewBillingChecker(t)})
			require.NoError(t, err)
			deletion = func() error { return projSvc.Delete(ctx, p.ID.Hex()) }
			creation = func() error {
				_, e := taskSvc.Create(ctx, &task.CreateInput{ProjectID: p.ID.Hex(), Title: "late"})
				return e
			}

			if tc.deleteFirst || tc.deleteAfterStore {
				require.ErrorIs(t, creation(), project.ErrProjectNotFound)
			} else {
				require.NoError(t, deletion())
			}
			require.Len(t, stored, 1, "the task was stored")
			assert.Empty(t, live)
		})
	}
}
