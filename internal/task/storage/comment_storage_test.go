//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// CommentStorageSuite runs integration tests for comment storage.
type CommentStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	store          *storage.CommentMongoStorage
}

func (s *CommentStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_comments")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.store = storage.NewCommentMongoStorage(ses, zap.NewNop())
	err = s.store.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *CommentStorageSuite) TearDownSuite() {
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

func (s *CommentStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("task_comments").DeleteMany(context.Background(), bson.D{})
	s.Require().NoError(err)
}

func TestCommentStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(CommentStorageSuite))
}

func commentCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func (s *CommentStorageSuite) newComment(tenantID string, taskID bson.ObjectID) *model.Comment {
	return &model.Comment{
		TenantID: tenantID,
		TaskID:   taskID,
		AuthorID: "user-1",
		Body:     "Test comment",
	}
}

func (s *CommentStorageSuite) TestCreate_And_FindByTaskID() {
	ctx := commentCtx("t1")
	taskID := bson.NewObjectID()

	c1 := s.newComment("t1", taskID)
	c1.Body = "First comment"
	err := s.store.Create(ctx, c1)
	s.Require().NoError(err)
	s.NotZero(c1.ID)
	s.NotZero(c1.CreatedAt)

	c2 := s.newComment("t1", taskID)
	c2.Body = "Second comment"
	err = s.store.Create(ctx, c2)
	s.Require().NoError(err)

	comments, err := s.store.FindByTaskID(ctx, taskID)
	s.Require().NoError(err)
	s.Len(comments, 2)
	// Chronological order (oldest first).
	s.Equal("First comment", comments[0].Body)
	s.Equal("Second comment", comments[1].Body)
}

func (s *CommentStorageSuite) TestFindByTaskID_TenantIsolation() {
	taskID := bson.NewObjectID()

	// Create comment for tenant-1.
	ctx1 := commentCtx("tenant-1")
	c1 := s.newComment("tenant-1", taskID)
	err := s.store.Create(ctx1, c1)
	s.Require().NoError(err)

	// Create comment for tenant-2.
	ctx2 := commentCtx("tenant-2")
	c2 := s.newComment("tenant-2", taskID)
	err = s.store.Create(ctx2, c2)
	s.Require().NoError(err)

	// Tenant-1 should only see their own comment.
	comments, err := s.store.FindByTaskID(ctx1, taskID)
	s.Require().NoError(err)
	s.Len(comments, 1)
	s.Equal("tenant-1", comments[0].TenantID)

	// Tenant-2 should only see their own comment.
	comments, err = s.store.FindByTaskID(ctx2, taskID)
	s.Require().NoError(err)
	s.Len(comments, 1)
	s.Equal("tenant-2", comments[0].TenantID)
}

func (s *CommentStorageSuite) TestSoftDelete() {
	ctx := commentCtx("t1")
	taskID := bson.NewObjectID()

	c := s.newComment("t1", taskID)
	err := s.store.Create(ctx, c)
	s.Require().NoError(err)

	err = s.store.SoftDelete(ctx, c.ID)
	s.Require().NoError(err)

	// Should no longer appear in FindByTaskID.
	comments, err := s.store.FindByTaskID(ctx, taskID)
	s.Require().NoError(err)
	s.Empty(comments)

	// Should no longer appear in FindByID.
	_, err = s.store.FindByID(ctx, c.ID)
	s.ErrorIs(err, task.ErrCommentNotFound)
}

func (s *CommentStorageSuite) TestSoftDelete_NotFound() {
	ctx := commentCtx("t1")
	err := s.store.SoftDelete(ctx, bson.NewObjectID())
	s.ErrorIs(err, task.ErrCommentNotFound)
}

func (s *CommentStorageSuite) TestFindByID() {
	ctx := commentCtx("t1")
	taskID := bson.NewObjectID()

	c := s.newComment("t1", taskID)
	err := s.store.Create(ctx, c)
	s.Require().NoError(err)

	found, err := s.store.FindByID(ctx, c.ID)
	s.Require().NoError(err)
	s.Equal(c.Body, found.Body)
	s.Equal(c.TaskID, found.TaskID)
}

func (s *CommentStorageSuite) TestFindByID_NotFound() {
	ctx := commentCtx("t1")
	_, err := s.store.FindByID(ctx, bson.NewObjectID())
	s.ErrorIs(err, task.ErrCommentNotFound)
}

func (s *CommentStorageSuite) TestEnsureIndexes() {
	err := s.store.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}
