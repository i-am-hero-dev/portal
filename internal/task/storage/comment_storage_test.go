//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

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
	ses   *mg.Session
	store *storage.CommentMongoStorage
}

func (s *CommentStorageSuite) SetupSuite() {
	s.ses = dockermongo.OwnDatabase(s.T())
	s.store = storage.NewCommentMongoStorage(s.ses, zap.NewNop())
	s.Require().NoError(s.store.EnsureIndexes(context.Background()))
}

func (s *CommentStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("task_comments").DeleteMany(context.Background(), bson.D{})
	s.Require().NoError(err)
}

func TestCommentStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	t.Parallel()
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

// The badge count is made by the database: only agent and system comments
// after the time, not the owner's, not old ones without an author type, not
// deleted ones, not another task's or tenant's.
func (s *CommentStorageSuite) TestCountNotByUserSince() {
	ctx := commentCtx("t1")
	taskID := bson.NewObjectID()
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	insert := func(tenantID string, tid bson.ObjectID, authorType string, at time.Time, deleted bool) {
		doc := bson.M{"tenantID": tenantID, "taskID": tid, "body": "x", "createdAt": at, "deletedAt": nil}
		if authorType != "-" {
			doc["authorType"] = authorType
		}
		if deleted {
			doc["deletedAt"] = at
		}
		_, err := s.ses.Collection("task_comments").InsertOne(context.Background(), doc)
		s.Require().NoError(err)
	}
	insert("t1", taskID, "agent", t0.Add(-time.Minute), false) // before the look
	insert("t1", taskID, "agent", t0.Add(time.Minute), false)  // counts
	insert("t1", taskID, "system", t0.Add(2*time.Minute), false)
	insert("t1", taskID, "user", t0.Add(3*time.Minute), false) // the owner's own
	insert("t1", taskID, "-", t0.Add(4*time.Minute), false)    // old, no author type
	insert("t1", taskID, "", t0.Add(4*time.Minute), false)
	insert("t1", taskID, "agent", t0.Add(5*time.Minute), true) // deleted
	insert("t1", bson.NewObjectID(), "agent", t0.Add(time.Minute), false)
	insert("t2", taskID, "agent", t0.Add(time.Minute), false)

	n, err := s.store.CountNotByUserSince(ctx, taskID, t0)
	s.Require().NoError(err)
	s.Equal(2, n)
}

// Comments of the same millisecond come in one order, however they were stored.
func (s *CommentStorageSuite) TestFindByTaskID_OneOrderForTheSameMoment() {
	taskID, at := bson.NewObjectID(), time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	a, b, c := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for _, id := range []bson.ObjectID{b, c, a} {
		_, err := s.ses.Collection("task_comments").InsertOne(context.Background(),
			bson.M{"_id": id, "tenantID": "t1", "taskID": taskID, "body": "x", "createdAt": at, "deletedAt": nil})
		s.Require().NoError(err)
	}
	got, err := s.store.FindByTaskID(commentCtx("t1"), taskID)
	s.Require().NoError(err)
	s.Require().Len(got, 3)
	s.Equal([]bson.ObjectID{a, b, c}, []bson.ObjectID{got[0].ID, got[1].ID, got[2].ID})
}

func (s *CommentStorageSuite) TestCreate_AnIDThatIsThere() {
	ctx := commentCtx("tenant-twice")
	c := s.newComment("tenant-twice", bson.NewObjectID())
	c.ID = bson.NewObjectID()
	s.Require().NoError(s.store.Create(ctx, c))
	again := *c
	s.Require().ErrorIs(s.store.Create(ctx, &again), task.ErrCommentExists)
}
