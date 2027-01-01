package apps

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/project/model"
	projsvc "iamhero.dev/internal/project/service"
	"iamhero.dev/pkg/tenant"
)

// Deleting a project through the project service, wired the way the hub wires
// it, soft-deletes it and tells the task tiers and the repo routes. What each of
// the two removes is checked in its own package.
func TestProjectDelete_RunsTheHubsHooks(t *testing.T) {
	ctx, id := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	projects := projectmocks.NewStorage(t)
	projects.EXPECT().FindByID(inTenant("alice"), id).Return(&model.Project{ID: id}, nil)
	projects.EXPECT().SoftDelete(inTenant("alice"), id).Return(nil)
	svc, err := projsvc.New(projsvc.Config{Storage: projects, Logger: zap.NewNop(), Publisher: event.NewNoopPublisher(zap.NewNop()), BillingChecker: projectmocks.NewBillingChecker(t)})
	require.NoError(t, err)
	tiers, routes := projectmocks.NewDeleteHook(t), projectmocks.NewDeleteHook(t)
	tiers.EXPECT().OnProjectDeleted(inTenant("alice"), id).Return(nil).Once()
	routes.EXPECT().OnProjectDeleted(inTenant("alice"), id).Return(nil).Once()
	hookProjectDelete(svc, tiers, routes)

	require.NoError(t, svc.Delete(ctx, id.Hex()))
}
