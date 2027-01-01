package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// A back that is marked as late may have put its task on hold already, so the mark is
// announced with the task.
func TestSetReviewLate_AnnouncesTheTask(t *testing.T) {
	c := &model.Comment{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Type: model.CommentReview}
	st, pub := mocks.NewCommentStorage(t), eventmocks.NewPublisher(t)
	st.EXPECT().FindByID(mock.Anything, c.ID).Return(c, nil).Once()
	st.EXPECT().SetReviewLate(mock.Anything, c.ID).Return(nil).Once()
	pub.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool {
		assert.Contains(t, string(e.Data), c.TaskID.Hex())
		return e.EventType == ReviewMarked && e.TenantID == "tenant-1"
	})).Return(nil).Once()

	require.NoError(t, (&CommentServiceImpl{storage: st, publisher: pub, log: zap.NewNop()}).SetReviewLate(testCtx(), c.ID))
}
