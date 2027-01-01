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

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func TestAskAgain_OnlyTheOwner(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})
	agent := actor.Set(testCtx(), actor.Actor{Type: actor.TypeAgent, ID: "claude"})
	_, err := svc.AskAgain(agent, bson.NewObjectID().Hex(), "Q1")
	require.ErrorContains(t, err, "only the owner")
}

type againStorage struct {
	*mocks.Storage
	*mocks.AskedAgainStore
}

// againTask has Q1, closed by two models, and n questions after it.
func againTask(status string, n int) *model.Task {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: status, QuestionSeq: n + 1, Questions: []model.Question{
		{ID: "Q1", Text: "May I?", RecordedBy: "codex", AnsweredAt: &at, AnsweredWith: model.AnswerMoot},
	}}
	for range n {
		t.Questions = append(t.Questions, model.Question{AnsweredAt: &at})
	}
	return t
}

// Another write comes first: the task is read again and everything is checked again.
func TestAskAgain_AfterAConflict(t *testing.T) {
	taken := againTask(model.StatusReview, 1)
	taken.Questions[1].ID, taken.Questions[1].AsksAgain = "Q2", "Q1"
	for name, c := range map[string]struct {
		then *model.Task
		why  string
	}{
		"another question took the number": {againTask(model.StatusReview, 1), ""},
		"the task was closed":              {againTask(model.StatusDone, 0), "open the task again"},
		"the 30th place was taken":         {againTask(model.StatusReview, model.MaxQuestions-1), "at most 30"},
		"the other click won":              {taken, "asked again already"},
	} {
		st := againStorage{mocks.NewStorage(t), mocks.NewAskedAgainStore(t)}
		first := againTask(model.StatusReview, 0)
		c.then.ID = first.ID
		st.Storage.EXPECT().FindByID(mock.Anything, first.ID).Return(first, nil).Once()
		st.Storage.EXPECT().FindByID(mock.Anything, first.ID).Return(c.then, nil)
		st.AskedAgainStore.EXPECT().AddAskedAgain(mock.Anything, first.ID, 1, mock.Anything).Return(false, nil).Once()
		if c.why == "" {
			st.AskedAgainStore.EXPECT().AddAskedAgain(mock.Anything, first.ID, 2, mock.MatchedBy(func(q *model.Question) bool { return q.ID == "Q3" })).Return(true, nil).Once()
		}
		svc, pub := newTestService(t, st, &mockProjectStorage{})
		_, err := svc.AskAgain(testCtx(), first.ID.Hex(), "Q1")
		if c.why == "" {
			require.NoError(t, err, name)
			assert.NotEmpty(t, pub.published, name)
			continue
		}
		assert.ErrorContains(t, err, c.why, name)
		assert.Empty(t, pub.published, name)
	}
}

func TestAskAgain_KeepsChanging(t *testing.T) {
	st := againStorage{mocks.NewStorage(t), mocks.NewAskedAgainStore(t)}
	tk := againTask(model.StatusReview, 0)
	st.Storage.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
	st.AskedAgainStore.EXPECT().AddAskedAgain(mock.Anything, tk.ID, 1, mock.Anything).Return(false, nil).Times(askAgainTries)
	svc, _ := newTestService(t, st, &mockProjectStorage{})
	_, err := svc.AskAgain(testCtx(), tk.ID.Hex(), "Q1")
	require.ErrorContains(t, err, "keep changing")
}

// The write may be stored: the pages are told, and the person hears that it failed.
func TestAskAgain_LostAnswer(t *testing.T) {
	st := againStorage{mocks.NewStorage(t), mocks.NewAskedAgainStore(t)}
	tk := againTask(model.StatusReview, 0)
	st.Storage.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
	lost := errors.New("connection reset")
	st.AskedAgainStore.EXPECT().AddAskedAgain(mock.Anything, tk.ID, 1, mock.Anything).
		RunAndReturn(func(context.Context, bson.ObjectID, int, *model.Question) (bool, error) { return false, lost }).Once()
	svc, pub := newTestService(t, st, &mockProjectStorage{})
	_, err := svc.AskAgain(testCtx(), tk.ID.Hex(), "Q1")
	require.ErrorIs(t, err, lost)
	assert.NotEmpty(t, pub.published)
}
