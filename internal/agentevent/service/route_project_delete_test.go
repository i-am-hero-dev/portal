package service_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/service"
)

// A deleted project takes its routes with it.
func TestRoutes_OnProjectDeleted(t *testing.T) {
	id := bson.NewObjectID()
	routes := mocks.NewRouteStorage(t)
	routes.EXPECT().DeleteProjectRoutes(t.Context(), id).Return(int64(2), nil)
	unused := struct {
		agentevent.ProjectSessionStorage
		agentevent.ProjectResolver
		agentevent.TaskResolver
	}{}
	svc, err := service.NewRouteService(service.RouteConfig{Storage: routes, Sessions: unused, Projects: unused, Tasks: unused, Logger: zap.NewNop()})
	require.NoError(t, err)
	require.NoError(t, svc.OnProjectDeleted(t.Context(), id))
}
