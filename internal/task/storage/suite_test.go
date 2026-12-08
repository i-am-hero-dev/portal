//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// TaskStorageSuite runs integration tests for task MongoStorage against
// a real MongoDB instance managed via dockertest.
type TaskStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	store          *storage.MongoStorage
}

func (s *TaskStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_tasks")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.store = storage.NewMongoStorage(ses, zap.NewNop())
	err = s.store.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *TaskStorageSuite) TearDownSuite() {
	if s.ses != nil {
		if err := s.ses.Client().Disconnect(context.Background()); err != nil {
			s.T().Logf("disconnect mongo client: %v", err)
		}
	}
	if s.mongoContainer != nil {
		if err := s.mongoContainer.Stop(); err != nil {
			s.T().Logf("stop mongo container: %v", err)
		}
	}
}

func (s *TaskStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("tasks").DeleteMany(context.Background(), bson.D{})
	s.Require().NoError(err)
	_, err = s.ses.Collection("task_counters").DeleteMany(context.Background(), bson.D{})
	s.Require().NoError(err)
}

// TestTaskStorageSuite is the testify suite runner. It is skipped in short mode
// because it requires a live Docker daemon to spin up MongoDB.
func TestTaskStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(TaskStorageSuite))
}

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func (s *TaskStorageSuite) newTask(tenantID, key string, projectID bson.ObjectID) *model.Task {
	return &model.Task{
		TenantID:  tenantID,
		ProjectID: projectID,
		Key:       key,
		Number:    1,
		Title:     "Task " + key,
		Status:    "todo",
		Type:      "chore",
		Priority:  "medium",
	}
}
