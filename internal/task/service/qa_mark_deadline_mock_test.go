package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	projectmocks "iamhero.dev/internal/project/mocks"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/tenant"
)

func yes(context.Context, *model.Task) (bool, error) { return true, nil }

// waits is the context of a caller that waits d for its answer.
func waits(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(answerby.With(tenant.Set(t.Context(), "acme")), d)
	t.Cleanup(cancel)
	return ctx
}

// The read of the parent inside its repair never answers: it ends with the mark's deadline and
// nothing is written.
func TestMarkQARound_AStalledParentKeepsTheDeadline(t *testing.T) {
	store, parent := mocks.NewStorage(t), bson.NewObjectID()
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusDone, ParentTaskID: &parent}
	store.EXPECT().FindByID(mock.Anything, epic.ID).Return(epic, nil)
	stalls := func(ctx context.Context, _ bson.ObjectID) (*model.Task, error) { <-ctx.Done(); return nil, ctx.Err() }
	store.EXPECT().FindByID(mock.Anything, parent).Return(&model.Task{ID: parent, Status: model.StatusDone}, nil).Once()
	store.EXPECT().FindByID(mock.Anything, parent).RunAndReturn(stalls)

	_, err := newReopenService(t, store).MarkQARound(waits(t, 50*time.Millisecond), epic.ID, bson.NewObjectID(), yes)

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// The live update never answers: the epic is written once and the caller does not wait for it.
func TestMarkQARound_AStalledNoticeDoesNotHoldTheCaller(t *testing.T) {
	r := newMarkRig(t)
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusDone}
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).Return(epic, nil)
	r.store.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()
	release := r.stalledNotice()

	_, err := r.svc.MarkQARound(waits(t, 5*time.Second), epic.ID, bson.NewObjectID(), yes)

	require.NoError(t, err)
	assert.True(t, <-r.limited, "the effects have a limit of their own")
	close(release)
}

type markRig struct {
	store   *mocks.Storage
	pub     *eventmocks.Publisher
	audit   *auditmocks.Service
	svc     *service.TaskService
	limited chan bool
}

func newMarkRig(t *testing.T) *markRig {
	t.Helper()
	r := &markRig{store: mocks.NewStorage(t), pub: eventmocks.NewPublisher(t), audit: auditmocks.NewService(t), limited: make(chan bool, 1)}
	projects := projectmocks.NewStorage(t)
	projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(nil, task.ErrTaskNotFound).Maybe()
	svc, err := service.New(service.Config{Storage: r.store, ProjectStorage: projects, Publisher: r.pub, AuditService: r.audit, Logger: zap.NewNop()})
	require.NoError(t, err)
	r.svc = svc
	return r
}

// quiet takes every audit row and live update.
func (r *markRig) quiet() {
	r.audit.EXPECT().Insert(mock.Anything, mock.Anything).Return().Maybe()
	r.pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
}

// stalledNotice holds the first live update until the returned channel is closed.
func (r *markRig) stalledNotice() chan struct{} {
	r.audit.EXPECT().Insert(mock.Anything, mock.Anything).Return().Maybe()
	release := make(chan struct{})
	r.pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *eventmodel.Event) error {
		_, has := ctx.Deadline()
		r.limited <- has
		<-release
		return nil
	}).Once()
	return release
}
