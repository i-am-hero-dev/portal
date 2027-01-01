package automerge

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/service"
	servicemocks "iamhero.dev/internal/delivery/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// webhooks is what takes the events of GitHub for these tasks of one project.
func webhooks(t *testing.T, store *deliverymocks.Storage, projectKey string, tasks ...*taskmodel.Task) *service.Service {
	t.Helper()
	routes, byKey, installs := servicemocks.NewRepoRoutes(t), servicemocks.NewTasks(t), servicemocks.NewInstallations(t)
	routes.EXPECT().RoutesByRemote(mock.Anything, mock.Anything).Return([]eventmodel.Route{{
		TenantID: "u1", ProjectID: tasks[0].ProjectID, ProjectKey: projectKey, Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal",
	}}, nil).Maybe()
	installs.EXPECT().Tenants(mock.Anything, mock.Anything).Return([]string{"u1"}, nil).Maybe()
	for _, task := range tasks {
		byKey.EXPECT().FindByKey(mock.Anything, task.Key).Return(task, nil).Maybe()
	}
	store.EXPECT().WithPR(mock.Anything, tasks[0].ProjectID, 7).Return(nil, nil).Maybe() // no other task has it
	svc, err := service.New(service.Config{Storage: store, Routes: routes, Tasks: byKey, Installs: installs, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc
}
