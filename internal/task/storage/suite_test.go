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
	ses   *mg.Session
	store *storage.MongoStorage
}

func (s *TaskStorageSuite) SetupSuite() {
	s.ses = dockermongo.OwnDatabase(s.T())
	s.store = storage.NewMongoStorage(s.ses, zap.NewNop())
	s.Require().NoError(s.store.EnsureIndexes(context.Background()))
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
	t.Parallel()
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
