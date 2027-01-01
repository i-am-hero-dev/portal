package service

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// A back of review_task counts only once it names its commit, which is a second write.
func TestSetReviewSHA_Announces(t *testing.T) {
	c := &model.Comment{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Type: model.CommentReview}
	comments, pub := mocks.NewCommentStorage(t), eventmocks.NewPublisher(t)
	comments.EXPECT().SetReviewSHA(mock.Anything, c.ID, "aaaaaaa1").Return(nil).Once()
	comments.EXPECT().FindByID(mock.Anything, c.ID).Return(c, nil)
	var topics []string
	pub.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool {
		topics = append(topics, e.EventType)
		return true
	})).Return(nil)
	s, err := NewCommentService(CommentConfig{Storage: comments, TaskStorage: mocks.NewStorage(t), Publisher: pub, Logger: zap.NewNop()})
	require.NoError(t, err)

	require.NoError(t, s.SetReviewSHA(commentTestCtx(), c.ID, "aaaaaaa1"))
	require.Contains(t, topics, ReviewNamed)
}
