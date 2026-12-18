package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type changeLog struct{ got []task.Change }

func (c *changeLog) TaskChanged(_ context.Context, ch task.Change) { c.got = append(c.got, ch) }

func serviceWithWatcher(t *testing.T, store *mockStorage) (*TaskService, *mockPublisher, *changeLog) {
	t.Helper()
	pub, log := &mockPublisher{}, &changeLog{}
	projects := &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}, nil
	}}
	svc, err := New(Config{Storage: store, ProjectStorage: projects, Publisher: pub, AuditService: audit.NewNoOpService(), Logger: zap.NewNop(), Watcher: log})
	require.NoError(t, err)
	return svc, pub, log
}

func eventTypes(p *mockPublisher) []string {
	out := make([]string, 0, len(p.published))
	for _, e := range p.published {
		out = append(out, e.EventType)
	}
	return out
}

// Assigning publishes task.assigned for outgoing webhooks and tells the
// watchers with the task attached; saving the same assignee again, or
// clearing it, tells nobody.
func TestTaskService_Update_AnnouncesANewAssignee(t *testing.T) {
	oid := bson.NewObjectID()
	existing := &taskmodel.Task{ID: oid, Key: "HERO-1", Title: "x", TenantID: "tenant-1"}
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { cp := *existing; return &cp, nil },
		updateFn:   func(_ context.Context, t *taskmodel.Task) error { existing = t; return nil },
	}
	svc, pub, watch := serviceWithWatcher(t, store)

	alice := "u-alice"
	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{AssigneeID: &alice})
	require.NoError(t, err)
	assert.Contains(t, eventTypes(pub), "task.assigned")
	require.Len(t, watch.got, 1)
	assert.Equal(t, task.ChangeAssignee, watch.got[0].Kind)
	require.NotNil(t, watch.got[0].Task)
	assert.Equal(t, "u-alice", *watch.got[0].Task.AssigneeID)

	pub.published, watch.got = nil, nil
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{AssigneeID: &alice})
	require.NoError(t, err)
	assert.NotContains(t, eventTypes(pub), "task.assigned", "same assignee again is not news")
	assert.Empty(t, watch.got)

	none := ""
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{AssigneeID: &none})
	require.NoError(t, err)
	assert.NotContains(t, eventTypes(pub), "task.assigned", "an unassignment has nobody to tell")
	assert.Empty(t, watch.got)
}

// A status move carries the task, so the watcher can see its assignee.
func TestTaskService_Update_StatusChangeCarriesTheTask(t *testing.T) {
	oid := bson.NewObjectID()
	who := "u-alice"
	existing := &taskmodel.Task{ID: oid, Key: "HERO-1", Title: "x", Status: "todo", AssigneeID: &who, TenantID: "tenant-1"}
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { cp := *existing; return &cp, nil },
		updateFn:   func(context.Context, *taskmodel.Task) error { return nil },
	}
	svc, _, watch := serviceWithWatcher(t, store)
	st := "in_progress"
	_, err := svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &st})
	require.NoError(t, err)
	var status *task.Change
	for i := range watch.got {
		if watch.got[i].Kind == task.ChangeStatus {
			status = &watch.got[i]
		}
	}
	require.NotNil(t, status)
	require.NotNil(t, status.Task)
	assert.Equal(t, "u-alice", *status.Task.AssigneeID)
}
