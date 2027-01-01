package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Every caller that asks about one comment gets the same question; one that was deleted is
// asked again under another id.
func TestAskOnce_OneQuestionPerComment(t *testing.T) {
	ctx, tk, about := tenant.Set(t.Context(), "acme"), &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}, bson.NewObjectID()
	comments, tasks, pub := taskmocks.NewCommentStorage(t), taskmocks.NewStorage(t), eventmocks.NewPublisher(t)
	tasks.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil).Maybe()
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	s, err := NewCommentService(CommentConfig{Storage: comments, TaskStorage: tasks, Publisher: pub, Logger: zap.NewNop()})
	require.NoError(t, err)

	var ids []bson.ObjectID
	stored := &model.Comment{Body: "go on?"}
	comments.EXPECT().Create(mock.Anything, mock.MatchedBy(func(c *model.Comment) bool {
		ids = append(ids, c.ID)
		return true
	})).Return(task.ErrCommentExists).Twice()
	comments.EXPECT().FindByID(mock.Anything, mock.Anything).Return(stored, nil).Twice()
	for range 2 {
		got, err := s.AskOnce(ctx, tk.ID.Hex(), about, "go on?")
		require.NoError(t, err)
		assert.Same(t, stored, got)
	}
	assert.Equal(t, ids[0], ids[1], "both callers try the same id")

	ids = nil
	comments.EXPECT().Create(mock.Anything, mock.Anything).Return(task.ErrCommentExists).Once()
	comments.EXPECT().FindByID(mock.Anything, mock.Anything).Return(nil, task.ErrCommentNotFound).Once()
	comments.EXPECT().Create(mock.Anything, mock.MatchedBy(func(c *model.Comment) bool {
		ids = append(ids, c.ID)
		return true
	})).Return(nil).Once()
	got, err := s.AskOnce(ctx, tk.ID.Hex(), about, "go on?")
	require.NoError(t, err)
	assert.NotEqual(t, stored.ID, got.ID)
	assert.Equal(t, model.CommentDecision, got.Type)
}
