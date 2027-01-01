package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func asksMerge(id, repo string, number int) model.Question {
	return model.Question{ID: id, Text: "Merge it?", OwnerHands: "the merge", MergePR: &model.PullRef{Repo: repo, Number: number}}
}

func TestEndMergeQuestions(t *testing.T) {
	merged := []task.MergedPull{{PullRef: model.PullRef{Repo: "acme/app", Number: 12}, SHA: "0123456789abcdef"}}
	setup := func() (*TaskService, *questionMem) {
		svc, mem := newQuestionFixture(t)
		*mem.t = model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusHold, HeldFrom: model.StatusReview, Questions: []model.Question{
			asksMerge("Q1", "Acme/App", 12), asksMerge("Q2", "acme/app", 1), asksMerge("Q3", "acme/web", 12), {ID: "Q4", Text: "#12 or #13?"},
		}}
		return svc, mem
	}
	ctx := tenant.Set(t.Context(), "u1")

	svc, mem := setup()
	pub := eventmocks.NewPublisher(t)
	svc.publisher = pub
	for range 2 { // the event ends the hold: on hold it is sent again, the first may be lost
		pub.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool { return e.EventType == "task.updated" })).Return(nil).Once()
		require.NoError(t, svc.EndMergeQuestions(ctx, mem.t.ID, merged))
		pub.AssertExpectations(t)
	}
	mem.t.Status = model.StatusReview
	require.NoError(t, svc.EndMergeQuestions(ctx, mem.t.ID, merged), "nothing is told of a task off hold")
	q := mem.t.Questions[0]
	assert.Equal(t, model.AnswerMoot, q.AnsweredWith)
	assert.Equal(t, "Pull request #12 of acme/app was merged as 01234567.", q.Answer)
	for _, other := range mem.t.Questions[1:] {
		assert.True(t, other.Open(), "%s asks something else", other.ID)
	}

	svc, mem = setup()
	mem.meanwhile = func() {
		at := utc.Now()
		mem.t.Questions[0].Answer, mem.t.Questions[0].AnsweredWith, mem.t.Questions[0].AnsweredAt = "No, wait.", model.AnswerOwn, &at
	}
	require.NoError(t, svc.EndMergeQuestions(ctx, mem.t.ID, merged), "the owner answered meanwhile")
	assert.Equal(t, "No, wait.", mem.t.Questions[0].Answer)

	svc, mem = setup()
	mem.t.Status, mem.t.HeldFrom = model.StatusCancelled, ""
	require.NoError(t, svc.EndMergeQuestions(ctx, mem.t.ID, merged))
	assert.True(t, mem.t.Questions[0].Open(), "the cancel says what becomes of it")
}

// A merge that is not ready any more ends only the named questions, unless one was answered.
func TestWithdrawMergeQuestions(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	*mem.t = model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusReview, Questions: []model.Question{
		asksMerge("Q1", "acme/app", 12), asksMerge("Q2", "acme/app", 13), asksMerge("Q3", "acme/app", 14),
	}}
	at := utc.Now()
	mem.t.Questions[1].Answer, mem.t.Questions[1].AnsweredWith, mem.t.Questions[1].AnsweredAt = "No.", model.AnswerOwn, &at
	pub := eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
	svc.publisher = pub

	require.NoError(t, svc.WithdrawMergeQuestions(tenant.Set(t.Context(), "u1"), mem.t.ID, []string{"Q1", "Q2"}, "a push came"))

	assert.Equal(t, model.AnswerMoot, mem.t.Questions[0].AnsweredWith)
	assert.Equal(t, "Withdrawn: a push came", mem.t.Questions[0].Answer)
	assert.Equal(t, "No.", mem.t.Questions[1].Answer)
	assert.True(t, mem.t.Questions[2].Open(), "not named")
}

func TestAskQuestions_KeepsThePullRequest(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	pull := &model.PullRef{Repo: "acme/app", Number: 12}
	_, _, err := svc.AskQuestions(testCtx(), mem.t.ID.Hex(), []task.QuestionInput{{Text: "Merge it?", MergePR: pull}})
	require.NoError(t, err)
	require.Len(t, mem.t.Questions, 1)
	assert.Equal(t, pull, mem.t.Questions[0].MergePR)
}

// The merge ended the question that the task waited for: it is back in review, and who
// closes merged tasks is told, once. A task that goes back to work is nobody's to close.
func TestSettleHold_TellsWhoClosesMergedTasks(t *testing.T) {
	for from, told := range map[string]int{model.StatusReview: 1, model.StatusInProgress: 0} {
		t.Run(from, func(t *testing.T) {
			tk := &model.Task{ID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1", Status: model.StatusHold, HeldFrom: from, Claim: claimUntil(time.Hour)} // held by its claimer
			st, holds, pub := mocks.NewStorage(t), mocks.NewHolds(t), eventmocks.NewPublisher(t)
			st.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
			st.EXPECT().Update(mock.Anything, tk).Return(nil).Once()
			holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil)
			pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Once()
			s := &TaskService{storage: st, holds: holds, publisher: pub, log: zap.NewNop()}
			var ended []bson.ObjectID
			s.SetHoldEnded(func(ctx context.Context, id bson.ObjectID) error {
				assert.Equal(t, "tenant-1", tenant.MustGet(ctx))
				ended = append(ended, id)
				return errors.New("no worker") // the daily look does it then
			})
			for range 2 {
				got, err := s.SettleHold(testCtx(), tk.ID)
				require.NoError(t, err)
				assert.Equal(t, from, got.Status)
			}
			assert.Len(t, ended, told)
		})
	}
}
