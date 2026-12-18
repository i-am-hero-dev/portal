package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type stubCreate struct {
	keys []string
	err  error
}

func (h *stubCreate) OnCreate(_ context.Context, t *taskmodel.Task) error {
	h.keys = append(h.keys, t.Key)
	return h.err
}

// The hook hears of a new task once; editing the description later does not
// tell it again (a tier is predicted at creation, not on edits), and a failing
// hook never fails the creation.
func TestCreateHook_CalledOnCreateNotOnEdit(t *testing.T) {
	oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, ProjectID: projectOID, Status: taskmodel.StatusTodo, Title: "x"}, nil
		},
		createFn:     func(context.Context, *taskmodel.Task) error { return nil },
		updateFn:     func(context.Context, *taskmodel.Task) error { return nil },
		nextNumberFn: func(context.Context, bson.ObjectID) (int64, error) { return 7, nil },
	}
	svc, _ := newTestService(t, store, gateProject(projectOID))
	hook := &stubCreate{err: errors.New("temporal down")}
	svc.SetCreateHook(hook)

	created, err := svc.Create(testCtx(), &task.CreateInput{ProjectID: projectOID.Hex(), Title: "Change the button colour"})
	require.NoError(t, err, "a failing hook does not fail the creation")
	assert.Equal(t, []string{created.Key}, hook.keys)

	desc := "A longer description of the work."
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Description: &desc})
	require.NoError(t, err)
	assert.Len(t, hook.keys, 1, "an edit does not predict again")
}

type stubAnswer struct {
	got []hookCall
	err error
}

type hookCall struct{ id, ref, with string }

func (h *stubAnswer) OnAnswered(_ context.Context, _ *taskmodel.Task, q *taskmodel.Question) error {
	h.got = append(h.got, hookCall{q.ID, q.Ref, q.AnsweredWith})
	return h.err
}

// Only a question with a Ref reaches the hook, with how it was answered; the
// hook's failure is shown to the owner, and the answer stays stored.
func TestAnswerHook_OnlyQuestionsWithARef(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	hook := &stubAnswer{}
	svc.SetAnswerHook(hook)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "plain?", Recommended: "yes"}, {Text: "split?", Recommended: "do", Ref: "tiersplit:g1"}})
	require.NoError(t, err)

	_, _, err = svc.AnswerQuestion(owner, id, "Q1", "", true)
	require.NoError(t, err)
	assert.Empty(t, hook.got, "a question without a Ref is not the hook's")

	hook.err = errors.New("temporal down")
	_, _, err = svc.AnswerQuestion(owner, id, "Q2", "", true)
	require.ErrorContains(t, err, "your answer to Q2 is saved")
	assert.Equal(t, []hookCall{{"Q2", "tiersplit:g1", taskmodel.AnswerRecommended}}, hook.got)
	assert.NotNil(t, mem.t.Questions[1].AnsweredAt, "the answer stays stored")
}

// One failing hook must not leave the other answers of the same batch without
// theirs: the owner cannot answer a stored question again.
func TestAnswerHook_EveryAnswerOfABatchIsActedOn(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	hook := &stubAnswer{err: errors.New("temporal down")}
	svc.SetAnswerHook(hook)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{
		{Text: "split a?", Recommended: "do", Ref: "tiersplit:g1"}, {Text: "split b?", Recommended: "do", Ref: "tiersplit:g2"},
	})
	require.NoError(t, err)

	_, _, err = svc.AnswerQuestions(owner, id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Accept: true}})
	require.Error(t, err)
	assert.Len(t, hook.got, 2, "the second answer still reached the hook")
	assert.NotNil(t, mem.t.Questions[1].AnsweredAt)
}

// A batch that fails part way: the answers stored before the failure still
// reach the hook.
func TestAnswerHook_PartialBatchStillNotifiesStoredAnswers(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	hook := &stubAnswer{}
	svc.SetAnswerHook(hook)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{
		{Text: "split a?", Recommended: "do", Ref: "tiersplit:g1"}, {Text: "split b?", Recommended: "do", Ref: "tiersplit:g2"},
	})
	require.NoError(t, err)
	mem.failAnswerOn = "Q2"

	_, _, err = svc.AnswerQuestions(owner, id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Accept: true}})
	require.Error(t, err)
	require.Len(t, hook.got, 1)
	assert.Equal(t, "Q1", hook.got[0].id)
}
