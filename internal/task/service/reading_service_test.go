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

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// readingRig is the reading service over mocks, with one task in todo.
type readingRig struct {
	svc   *service.ReadingService
	store *mocks.ReadingStorage
	task  *model.Task
	ctx   context.Context
}

func newReadingRig(t *testing.T) *readingRig {
	t.Helper()
	store, pub := mocks.NewReadingStorage(t), eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	r := &readingRig{
		svc: service.NewReadingService(store, pub, zap.NewNop()), store: store, ctx: tenant.Set(t.Context(), "u1"),
		task: &model.Task{
			ID: bson.NewObjectID(), Key: "WORK-1", Title: "work task", Status: model.StatusTodo,
			Scenarios: []model.Scenario{{ID: "S1", Text: "Scenario: it works", Tag: "@manual"}},
		},
	}
	store.EXPECT().FindByID(mock.Anything, r.task.ID).Return(r.task, nil).Maybe()
	return r
}

// The reading keeps the text as it is, tags included, and takes over the open back.
func TestStartReading_KeepsTheTextAndTheBack(t *testing.T) {
	r := newReadingRig(t)
	r.task.Reading = &model.Reading{Hash: "older", Outcome: model.ReadingBack}
	id := bson.NewObjectID()
	r.store.EXPECT().SetReading(mock.Anything, r.task, mock.Anything, mock.Anything).Return(true, nil).Once()
	got, err := r.svc.StartReading(r.ctx, r.task, id, "codex-1", 0)
	require.NoError(t, err)
	assert.Equal(t, id, got.ID)
	assert.Equal(t, r.task.TextHash(), got.Hash)
	assert.Equal(t, r.task.TextToRead(), got.Text)
	assert.Contains(t, got.Text, "@manual")
	assert.True(t, got.SentBack)
	assert.WithinDuration(t, utc.Now().Add(2*time.Hour), got.ExpiresAt, time.Minute)
}

// What refuses a start, before the write and by the write.
func TestStartReading_Refused(t *testing.T) {
	for name, c := range map[string]struct {
		before func(x *model.Task)
		// stored is the task that the refused write found.
		stored func(r *readingRig) *model.Task
		want   error
	}{
		"closed":           {func(x *model.Task) { x.Status = model.StatusDone }, nil, task.ErrHandoffClosed},
		"worked on":        {func(x *model.Task) { x.FirstHandOut = &model.HandedOut{} }, nil, task.ErrReadingNotNeeded},
		"closed meanwhile": {nil, func(*readingRig) *model.Task { return &model.Task{Status: model.StatusDone} }, task.ErrHandoffClosed},
		"another text now": {nil, func(*readingRig) *model.Task {
			return &model.Task{Reading: &model.Reading{Hash: "other"}}
		}, task.ErrHandoffChanged},
		"being read": {nil, func(r *readingRig) *model.Task {
			return &model.Task{Reading: &model.Reading{Hash: r.task.TextHash(), ExpiresAt: utc.Now().Add(time.Hour)}}
		}, task.ErrBeingRead},
		"it ran out meanwhile": {nil, func(r *readingRig) *model.Task {
			return &model.Task{Reading: &model.Reading{Hash: r.task.TextHash()}}
		}, task.ErrHandoffChanged},
		"answered": {nil, func(r *readingRig) *model.Task {
			return &model.Task{Reading: &model.Reading{Hash: r.task.TextHash(), Outcome: model.ReadingBack}}
		}, task.ErrReadAlready},
	} {
		t.Run(name, func(t *testing.T) {
			r := newReadingRig(t)
			if c.before != nil {
				c.before(r.task)
			}
			if c.stored != nil {
				found := c.stored(r)
				store := mocks.NewReadingStorage(t)
				store.EXPECT().SetReading(mock.Anything, r.task, mock.Anything, mock.Anything).Return(false, nil).Once()
				store.EXPECT().FindByID(mock.Anything, r.task.ID).Return(found, nil).Once()
				r.svc = service.NewReadingService(store, eventmocks.NewPublisher(t), zap.NewNop())
			}
			_, err := r.svc.StartReading(r.ctx, r.task, bson.NewObjectID(), "codex-1", 0)
			require.ErrorIs(t, err, c.want)
		})
	}
}
