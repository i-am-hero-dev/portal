package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type fakePublisher struct {
	refuse, down error
	started      []string
}

func (f *fakePublisher) CheckPublish(context.Context, *model.Task, *model.Publish) error {
	return f.refuse
}

func (f *fakePublisher) StartPublish(_ context.Context, _, qid string) error {
	if f.down != nil {
		return f.down
	}
	f.started = append(f.started, qid)
	return nil
}

func publishQuestion() task.QuestionInput {
	return task.QuestionInput{
		Text: "Publish v1.2.0?", Recommended: "Yes", OwnerHands: "Permission to publish",
		Publish: &model.Publish{Repo: "acme/lib", Version: "v1.2.0", SHA: "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334"},
	}
}

func TestPublish_OnlyTheOwnersAcceptStartsIt(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	f, triage, id := &fakePublisher{}, &fakeTriage{}, mem.t.ID.Hex()
	svc.SetPublisher(f)
	svc.SetQuestionTriage(triage)
	_, _, err := svc.AskQuestions(agentCtx(), id, []task.QuestionInput{publishQuestion(), publishQuestion()})
	require.NoError(t, err)
	require.Empty(t, triage.started, "only the owner can say yes")
	require.False(t, mem.t.Questions[0].MayPublish())

	_, _, err = svc.AnswerQuestion(agentCtx(), id, "Q1", "", true)
	require.Error(t, err, "an agent")
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q1", "yes, publish it", false)
	require.NoError(t, err)
	require.Empty(t, f.started, "own words publish nothing")
	require.False(t, mem.t.Questions[0].MayPublish())

	f.down = errors.New("temporal is down")
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q2", "", true)
	require.ErrorContains(t, err, "press the button again")
	require.True(t, mem.t.Questions[1].Open(), "the owner can press again")
	f.down = errx.Forbidden("only the owner of this account can publish")
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q2", "", true)
	require.EqualError(t, err, "only the owner of this account can publish")
	f.down = nil
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q2", "", true)
	require.NoError(t, err)
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q2", "", true)
	require.Error(t, err, "answered already")
	require.Equal(t, []string{"Q2"}, f.started)
	require.True(t, mem.t.Questions[1].MayPublish())
}

func TestPublish_RefusedQuestionsAreNotStored(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	ask := func(change func(q *task.QuestionInput)) error {
		q := publishQuestion()
		change(&q)
		_, _, err := svc.AskQuestions(agentCtx(), mem.t.ID.Hex(), []task.QuestionInput{q})
		return err
	}
	same := func(*task.QuestionInput) {}
	require.ErrorContains(t, ask(same), "publishes no library")
	svc.SetPublisher(&fakePublisher{refuse: errors.New("no ok review")})
	require.ErrorContains(t, ask(same), "no ok review")
	svc.SetPublisher(&fakePublisher{})
	for _, change := range []func(q *task.QuestionInput){
		func(q *task.QuestionInput) { q.Answer = "the owner said yes" },
		func(q *task.QuestionInput) { q.OwnerHands = "" },
		func(q *task.QuestionInput) { q.Recommended = "" },
	} {
		require.ErrorContains(t, ask(change), "publish goes with an open question")
	}
	require.Empty(t, mem.t.Questions)
}
