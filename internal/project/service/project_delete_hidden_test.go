package service_test

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/project/service"
	taskmocks "iamhero.dev/internal/task/mocks"
)

// A project the caller may not see, such as one of another area, keeps its tasks.
func TestService_Delete_HiddenProjectKeepsItsTasks(t *testing.T) {
	id := bson.NewObjectID()
	store := mocks.NewStorage(t)
	store.EXPECT().FindByID(mock.Anything, id).Return(nil, project.ErrProjectNotFound)
	svc, err := service.New(service.Config{Storage: store, TaskStorage: taskmocks.NewStorage(t), Logger: zap.NewNop(), Publisher: event.NewNoopPublisher(zap.NewNop()), BillingChecker: struct{ project.BillingChecker }{}})
	require.NoError(t, err)
	require.ErrorIs(t, svc.Delete(t.Context(), id.Hex()), project.ErrProjectNotFound)
}
