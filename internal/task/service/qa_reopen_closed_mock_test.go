package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// A repeat of the revert does not overrule somebody who closed the parent after the child
// was reopened; a parent closed before that, or by the system, is reopened.
func TestReopenDoneParent_APersonsLaterCloseStays(t *testing.T) {
	reopened := utc.Now()
	for name, c := range map[string]struct {
		by    string
		after time.Duration
		kept  bool
	}{
		"a person, later":     {"user", time.Minute, true},
		"an agent, at once":   {"agent", 0, true},
		"a person, before it": {"user", -time.Minute, false},
		"the system, later":   {"system", time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			store, projects, id := mocks.NewStorage(t), projectmocks.NewStorage(t), bson.NewObjectID()
			parent := &model.Task{ID: id, Status: model.StatusDone, StatusHistory: []model.StatusChange{
				{To: model.StatusDone, ActorType: c.by, ChangedAt: reopened.Add(c.after)}}}
			child := &model.Task{ID: bson.NewObjectID(), ParentTaskID: &id, StatusHistory: []model.StatusChange{
				{To: model.StatusTodo, ActorType: "system", Reason: service.ReasonQAReopen, ChangedAt: reopened}}}
			store.EXPECT().FindByID(mock.Anything, child.ID).Return(&model.Task{Status: model.StatusTodo}, nil).Maybe()
			store.EXPECT().FindByID(mock.Anything, id).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) {
				read := *parent // each read its own: a try changes what it was given
				return &read, nil
			})
			if !c.kept { // the write is refused here: that it was tried is what counts
				projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&projectmodel.Project{}, nil)
				store.EXPECT().Update(mock.Anything, mock.Anything).Return(errx.Validation("refused"))
			}
			svc, err := service.New(service.Config{Storage: store, ProjectStorage: projects, Publisher: eventmocks.NewPublisher(t),
				AuditService: auditmocks.NewService(t), Logger: zap.NewNop()})
			require.NoError(t, err)

			err = svc.ReopenDoneParent(t.Context(), child)
			require.Equal(t, c.kept, err == nil, "%v", err)
		})
	}
}

// The same holds for an ancestor above a parent that is open already.
func TestReopenDoneParent_APersonsCloseOfAGrandparentStays(t *testing.T) {
	store, reopened := mocks.NewStorage(t), utc.Now()
	grand := &model.Task{ID: bson.NewObjectID(), Status: model.StatusDone, StatusHistory: []model.StatusChange{
		{To: model.StatusDone, ActorType: "user", ChangedAt: reopened.Add(time.Minute)}}}
	parent := &model.Task{ID: bson.NewObjectID(), ParentTaskID: &grand.ID, Status: model.StatusInProgress}
	child := &model.Task{ParentTaskID: &parent.ID, StatusHistory: []model.StatusChange{
		{To: model.StatusTodo, ActorType: "system", Reason: service.ReasonQAReopen, ChangedAt: reopened}}}
	store.EXPECT().FindByID(mock.Anything, parent.ID).Return(parent, nil).Once()
	store.EXPECT().FindByID(mock.Anything, grand.ID).Return(grand, nil).Once()
	store.EXPECT().FindByID(mock.Anything, child.ID).Return(&model.Task{Status: model.StatusTodo}, nil).Once()

	require.NoError(t, newReopenService(t, store).ReopenDoneParent(t.Context(), child))
}

// A person closes the parent between the read and the guarded write: the next try sees it.
func TestReopenDoneParent_ACloseBetweenReadAndWriteStays(t *testing.T) {
	store, projects, reopened := mocks.NewStorage(t), projectmocks.NewStorage(t), utc.Now()
	id := bson.NewObjectID()
	child := &model.Task{ID: bson.NewObjectID(), ParentTaskID: &id, StatusHistory: []model.StatusChange{
		{To: model.StatusTodo, ActorType: "system", Reason: service.ReasonQAReopen, ChangedAt: reopened}}}
	closedBy := func(by string, at time.Time) *model.Task {
		return &model.Task{ID: id, Status: model.StatusDone, StatusHistory: []model.StatusChange{{To: model.StatusDone, ActorType: by, ChangedAt: at}}}
	}
	projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&projectmodel.Project{}, nil)
	store.EXPECT().FindByID(mock.Anything, id).Return(closedBy("user", reopened.Add(-time.Hour)), nil).Once()
	store.EXPECT().Update(mock.Anything, mock.Anything).Return(task.ErrTaskChanged).Once()
	store.EXPECT().FindByID(mock.Anything, id).Return(closedBy("user", reopened.Add(time.Minute)), nil).Once()
	store.EXPECT().FindByID(mock.Anything, child.ID).Return(&model.Task{Status: model.StatusTodo}, nil).Once()
	svc, err := service.New(service.Config{Storage: store, ProjectStorage: projects, Publisher: eventmocks.NewPublisher(t),
		AuditService: auditmocks.NewService(t), Logger: zap.NewNop()})
	require.NoError(t, err)

	require.NoError(t, svc.ReopenDoneParent(t.Context(), child))
}
