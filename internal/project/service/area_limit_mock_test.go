package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// A token limited to areas puts a new project without an area into its own, and
// neither creates one outside its areas nor moves one out: nothing is written.
func TestAreaLimit_ProjectsStayInTheAreas(t *testing.T) {
	store, billing, events := mocks.NewStorage(t), mocks.NewBillingChecker(t), eventmocks.NewPublisher(t)
	svc, err := service.New(service.Config{Storage: store, BillingChecker: billing, Publisher: events, Logger: zap.NewNop()})
	require.NoError(t, err)
	work := &model.Project{ID: bson.NewObjectID(), Key: "WORK", Area: "Work"}
	billing.EXPECT().CheckProjectLimit(mock.Anything).Return(nil).Twice()
	store.EXPECT().FindByTenant(mock.Anything).Return([]*model.Project{work}, nil)
	store.EXPECT().FindByID(mock.Anything, work.ID).Return(work, nil).Once()
	ctx := areascope.With(tenantCtx("u1"), &areascope.Scope{Areas: []string{"Work"}})

	store.EXPECT().UsedKeys(mock.Anything, mock.Anything).Return(nil, nil).Once()
	store.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p *model.Project) bool { return p.Area == "Work" })).Return(nil).Once()
	events.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Once()
	_, err = svc.Create(ctx, &project.CreateInput{Name: "New work thing"})
	require.NoError(t, err)

	_, err = svc.Create(ctx, &project.CreateInput{Name: "Elsewhere", Area: "Home"})
	assert.Equal(t, 403, errx.HTTPStatus(err), "got %v", err)
	home := "Home"
	_, err = svc.Update(ctx, work.ID.Hex(), &project.UpdateInput{Area: &home})
	assert.Equal(t, 403, errx.HTTPStatus(err), "got %v", err)
}
