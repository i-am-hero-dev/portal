package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	auditmodel "iamhero.dev/internal/audit/model"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
)

// Written late, after the task moved on: the audit row is still of the reopen. A live update
// that fails is told to the caller.
func TestAuditQAReopen_WritesTheMoveOfTheReopen(t *testing.T) {
	pub, audit := eventmocks.NewPublisher(t), auditmocks.NewService(t)
	svc, err := service.New(service.Config{Storage: mocks.NewStorage(t), ProjectStorage: projectmocks.NewStorage(t), Publisher: pub,
		AuditService: audit, Logger: zap.NewNop()})
	require.NoError(t, err)
	moved := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusDone}
	audit.EXPECT().Insert(mock.Anything, mock.MatchedBy(func(a *auditmodel.Audit) bool {
		return a.From == model.StatusDone && a.To == model.StatusTodo && a.ObjectID == moved.ID.Hex()
	})).Return().Once()
	down := errors.New("no broker")
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(down).Once()

	ctx := tenant.Set(t.Context(), "acme")
	svc.AuditQAReopen(ctx, moved)
	require.ErrorIs(t, svc.PublishQAReopen(ctx, moved), down)
	assert.Equal(t, model.StatusDone, moved.Status)
}
