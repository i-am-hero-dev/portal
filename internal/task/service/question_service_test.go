package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// questionMem keeps questions in memory like the Mongo storage does.
type questionMem struct {
	*mockStorage
	t *model.Task
	// failAnswerOn makes storing the answer of this question id fail.
	failAnswerOn string
}

func (m *questionMem) AddQuestions(_ context.Context, _ bson.ObjectID, prevSeq int, qs []model.Question, seq int) error {
	if m.t.QuestionSeq != prevSeq {
		return errx.Conflict("changed meanwhile")
	}
	m.t.Questions, m.t.QuestionSeq = append(m.t.Questions, qs...), seq
	return nil
}

func (m *questionMem) AnswerQuestion(_ context.Context, _ bson.ObjectID, qid, answer, with string, at time.Time) error {
	if qid == m.failAnswerOn {
		return errx.Conflict("storage down")
	}
	for i := range m.t.Questions {
		if q := &m.t.Questions[i]; q.ID == qid && q.Open() {
			q.Answer, q.AnsweredWith, q.AnsweredAt = answer, with, &at
			return nil
		}
	}
	return errx.Conflict("already answered")
}

func (m *questionMem) ListWithOpenQuestions(context.Context) ([]*model.Task, error) {
	return []*model.Task{m.t}, nil
}

func (m *questionMem) CountOpenQuestions(context.Context) (int, error) { return m.t.OpenQuestions(), nil }

func newQuestionFixture(t *testing.T) (*TaskService, *questionMem) {
	t.Helper()
	mem := &questionMem{mockStorage: &mockStorage{}, t: &model.Task{ID: bson.NewObjectID()}}
	mem.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		cp := *mem.t
		cp.Questions = append([]model.Question(nil), mem.t.Questions...)
		return &cp, nil
	}
	svc, _ := newTestService(t, mem, &mockProjectStorage{})
	return svc, mem
}

func TestQuestions_AskNumbersAndValidates(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	agent := actor.Set(testCtx(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	id := mem.t.ID.Hex()

	_, added, err := svc.AskQuestions(agent, id, []task.QuestionInput{{Text: " Repo or vault? ", Why: "public mirror", Recommended: "repo"}, {Text: "Caps?"}})
	require.NoError(t, err)
	require.Equal(t, "Q1", added[0].ID)
	require.Equal(t, "Q2", added[1].ID)
	require.Equal(t, "Repo or vault?", added[0].Text, "trimmed")
	require.Equal(t, "Claude", added[0].AskedBy)
	_, added, err = svc.AskQuestions(agent, id, []task.QuestionInput{{Text: "Third"}})
	require.NoError(t, err)
	require.Equal(t, "Q3", added[0].ID, "ids continue")

	for _, bad := range [][]task.QuestionInput{nil, {{Text: "  "}}, {{Text: strings.Repeat("x", model.MaxQuestionChars+1)}}, make([]task.QuestionInput, model.MaxQuestionsPerAsk+1)} {
		_, _, err = svc.AskQuestions(agent, id, bad)
		var de *errx.Error
		require.ErrorAs(t, err, &de)
		require.Equal(t, errx.KindValidation, de.Kind())
	}
}

func TestQuestions_OnlyTheOwnerAnswers(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "A?", Recommended: "yes"}, {Text: "B?"}})
	require.NoError(t, err)

	agent := actor.Set(owner, actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	_, _, err = svc.AnswerQuestion(agent, id, "Q1", "", true)
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind(), "an agent cannot decide its own question")

	_, q, err := svc.AnswerQuestion(owner, id, "Q1", "ignored", true)
	require.NoError(t, err)
	require.Equal(t, "yes", q.Answer)
	require.Equal(t, model.AnswerRecommended, q.AnsweredWith)

	_, _, err = svc.AnswerQuestion(owner, id, "Q2", "", true)
	require.ErrorContains(t, err, "no recommendation")
	_, _, err = svc.AnswerQuestion(owner, id, "Q2", "  ", false)
	require.ErrorContains(t, err, "write an answer")
	_, q, err = svc.AnswerQuestion(owner, id, "Q2", "no, the vault", false)
	require.NoError(t, err)
	require.Equal(t, model.AnswerOwn, q.AnsweredWith)

	_, _, err = svc.AnswerQuestion(owner, id, "Q1", "again", false)
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindConflict, de.Kind(), "a second answer does not overwrite the first")
	_, _, err = svc.AnswerQuestion(owner, id, "Q9", "x", false)
	require.ErrorContains(t, err, "no question Q9")
	n, err := svc.CountOpenQuestions(owner)
	require.NoError(t, err)
	require.Zero(t, n)
}

// A decision the owner gave in the chat is recorded answered at once and
// marked as such; a question without an answer stays open.
func TestQuestions_AskWithChatAnswerIsStoredAnswered(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	agent := actor.Set(testCtx(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	id := mem.t.ID.Hex()

	_, added, err := svc.AskQuestions(agent, id, []task.QuestionInput{
		{Text: "Gap between posts?", Recommended: "90 min", Answer: " 120 min, replies not blocked "},
		{Text: "Still open?"},
	})
	require.NoError(t, err)
	require.False(t, added[0].Open())
	require.Equal(t, "120 min, replies not blocked", added[0].Answer)
	require.Equal(t, model.AnswerChat, added[0].AnsweredWith)
	require.True(t, added[1].Open())
	require.Equal(t, 1, mem.t.OpenQuestions())

	_, _, err = svc.AskQuestions(agent, id, []task.QuestionInput{{Text: "Long?", Answer: strings.Repeat("x", model.MaxQuestionAnswerChars+1)}})
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindValidation, de.Kind())
}
