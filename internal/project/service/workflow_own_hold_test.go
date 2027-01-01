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
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// A workflow saved with a status hold of its own can be replaced by one without
// it: hold is stored beside the workflow, so no task is counted for it.
func TestUpdateWorkflow_DropsAnOwnStatusHold(t *testing.T) {
	id := bson.NewObjectID()
	old := &taskmodel.StatusWorkflow{Statuses: []string{"queued", "hold", "done"}, Transitions: map[string][]string{"queued": {"hold"}, "hold": {"done"}}}
	next := &taskmodel.StatusWorkflow{Statuses: []string{"queued", "paused", "done"}, Transitions: map[string][]string{"queued": {"paused"}, "paused": {"done"}}}
	store := mocks.NewStorage(t)
	store.EXPECT().FindByID(mock.Anything, id).Return(&model.Project{ID: id, Settings: model.Settings{StatusWorkflow: old}}, nil)
	store.EXPECT().Update(mock.Anything, mock.Anything, mock.MatchedBy(func(p *model.Project) bool {
		return p.ID == id && p.Settings.StatusWorkflow == next
	})).Return(nil)
	log := zap.NewNop()
	svc, err := service.New(service.Config{Storage: store, TaskStorage: taskmocks.NewStorage(t), Logger: log, Publisher: event.NewNoopPublisher(log), BillingChecker: struct{ project.BillingChecker }{}})
	require.NoError(t, err)
	require.NoError(t, svc.UpdateWorkflow(tenant.Set(t.Context(), "alice"), id.Hex(), next))
}
