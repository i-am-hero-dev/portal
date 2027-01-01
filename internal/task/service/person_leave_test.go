package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A person who left has their claims released, only the very claim that was
// read, and is nobody's assignee. One that somebody else holds by now, and a
// task another run of the cleanup has taken, are not counted.
func TestLetGo(t *testing.T) {
	ctx := tenant.Set(context.Background(), "team")
	claimed := func() *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Claim: &taskmodel.Claim{ActorID: "bob", ClaimedAt: utc.Now()}}
	}
	his, gone := claimed(), claimed()
	assigned, taken := &taskmodel.Task{ID: bson.NewObjectID()}, &taskmodel.Task{ID: bson.NewObjectID()}

	store, people := mocks.NewStorage(t), mocks.NewPersonTasks(t)
	people.EXPECT().ClaimedFor(ctx, "bob", mock.MatchedBy(func(at time.Time) bool { return utc.Now().Sub(at).Abs() < time.Minute })).Return([]*taskmodel.Task{his, gone}, nil)
	store.EXPECT().ClearClaimExact(ctx, his.ID, "bob", his.Claim.ClaimedAt).Return(nil)
	store.EXPECT().ClearClaimExact(ctx, gone.ID, "bob", gone.Claim.ClaimedAt).Return(task.ErrClaimNotHeld)
	store.EXPECT().AppendClaimEvent(mock.Anything, his.ID, mock.MatchedBy(func(ev taskmodel.ClaimEvent) bool {
		return ev.Action == taskmodel.ClaimActionReleased
	})).Return(nil)
	theirs := mock.MatchedBy(func(id bson.ObjectID) bool { return id == his.ID || id == assigned.ID })
	store.EXPECT().FindByID(mock.Anything, theirs).Return(&taskmodel.Task{}, nil).Maybe()
	people.EXPECT().AssignedTo(ctx, "bob").Return([]*taskmodel.Task{assigned, taken}, nil)
	people.EXPECT().Unassign(ctx, assigned.ID, "bob").Return(true, nil)
	people.EXPECT().Unassign(ctx, taken.ID, "bob").Return(false, nil)

	pub := &mockPublisher{}
	svc, err := New(Config{Storage: struct {
		*mocks.Storage
		*mocks.PersonTasks
	}{store, people}, ProjectStorage: &mockProjectStorage{}, Publisher: pub, AuditService: audit.NewNoOpService(), Logger: zap.NewNop()})
	require.NoError(t, err)

	released, unassigned, err := svc.LetGo(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, 1, released)
	assert.Equal(t, 1, unassigned)
	var told []string
	for _, e := range pub.published {
		told = append(told, e.EventType)
	}
	assert.Contains(t, told, "task.released")
	assert.Contains(t, told, "task.updated")
}
