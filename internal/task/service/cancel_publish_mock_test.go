package service

import (
	"testing"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// A cancel closes a question as moot and nothing more: no scenario, no publish, and the
// revision the caller holds is the stored one.
func TestCancel_DecidesNothing(t *testing.T) {
	tk := &model.Task{
		ID: bson.NewObjectID(), Status: model.StatusCancelled, CancelReason: "duplicate", Rev: 4,
		StatusHistory: []model.StatusChange{{From: model.StatusTodo, To: model.StatusCancelled, Questions: new(1)}},
		Questions: []model.Question{{
			ID: "Q1", Text: "Publish v1.2.0?", Recommended: "Yes", OwnerHands: "permission to publish",
			Publish: &model.Publish{Repo: "acme/lib", Version: "v1.2.0"},
		}},
	}
	st := servicemocks.NewQuestionStore(t)
	st.EXPECT().CloseCancelledQuestion(mock.Anything, tk.ID, "Q1", "Task cancelled: duplicate", "duplicate", mock.Anything).Return(nil).Once()
	s := &TaskService{storage: struct {
		*mocks.Storage
		*servicemocks.QuestionStore
	}{mocks.NewStorage(t), st}, libraries: mocks.NewPublisher(t)}

	s.closeQuestionsOfCancel(testCtx(), tk)

	assert.Equal(t, int64(5), int64(tk.Rev))
	assert.Equal(t, model.AnswerMoot, tk.Questions[0].AnsweredWith)
	assert.False(t, tk.Questions[0].MayPublish())
	assert.Empty(t, tk.Scenarios)
}
