//go:build integration

package storage_test

import (
	"context"
	"sync"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

const gateTenant = "tenant-qagate"

// gate is the task service over the real storage; moves counts the announced moves.
func (s *TaskStorageSuite) gate(moves int) *service.TaskService {
	s.T().Helper()
	return s.gateOn(s.store, moves)
}

func (s *TaskStorageSuite) gateOn(store task.Storage, moves int) *service.TaskService {
	s.T().Helper()
	pub, audit := eventmocks.NewPublisher(s.T()), auditmocks.NewService(s.T())
	projects := projectmocks.NewStorage(s.T())
	// A try that is refused has checked the workflow already, so this one has no count.
	projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&projectmodel.Project{}, nil).Maybe()
	if moves > 0 {
		pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Times(moves)
		audit.EXPECT().Insert(mock.Anything, mock.Anything).Return().Times(moves)
	}
	svc, err := service.New(service.Config{Storage: store, ProjectStorage: projects, Publisher: pub,
		AuditService: audit, Logger: zap.NewNop()})
	s.Require().NoError(err)
	return svc
}

// epic stores a record as one from before this change: no marks and no revision.
func (s *TaskStorageSuite) epic(ctx context.Context, status string, parent *bson.ObjectID) *model.Task {
	s.T().Helper()
	// Each in a project of its own, so the number is free.
	t := &model.Task{ID: bson.NewObjectID(), TenantID: gateTenant, ProjectID: bson.NewObjectID(), Number: 1,
		Key: "DEMO-" + bson.NewObjectID().Hex(), Title: "Epic", Status: status, ParentTaskID: parent}
	s.Require().NoError(s.store.Create(ctx, t))
	_, err := s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: "$unset", Value: bson.D{{Key: "rev", Value: ""}}}})
	s.Require().NoError(err)
	return s.gateRead(ctx, t.ID)
}

func (s *TaskStorageSuite) gateRead(ctx context.Context, id bson.ObjectID) *model.Task {
	s.T().Helper()
	t, err := s.store.FindByID(ctx, id)
	s.Require().NoError(err)
	return t
}

// saveDone writes done on the copy as a close does: only while nobody wrote since.
func (s *TaskStorageSuite) saveDone(ctx context.Context, t *model.Task) error {
	rev := t.Rev
	t.Status, t.PendingRev = model.StatusDone, &rev
	return s.store.Update(ctx, t)
}

func (s *TaskStorageSuite) atOnce(ctx context.Context, svc *service.TaskService, id bson.ObjectID, rounds ...bson.ObjectID) {
	s.T().Helper()
	var wg sync.WaitGroup
	errs := make([]error, len(rounds))
	for i, round := range rounds {
		wg.Go(func() { _, errs[i] = svc.MarkQARound(ctx, id, round, always) })
	}
	wg.Wait()
	for _, err := range errs {
		s.Require().NoError(err)
	}
}

// always is the judgment of a round whose findings block the epic.
func always(context.Context, *model.Task) (bool, error) { return true, nil }
