package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func kindOf(t *testing.T, err error) errx.Kind {
	t.Helper()
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	return de.Kind()
}

func TestSettleQuestions(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	mem.t.Questions = []model.Question{
		{ID: "Q1", Recommended: "Yes.", OwnerHands: "the install", SessionID: "s-1", AskedBy: "Claude", Positions: []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "against", Model: "Codex"}}},
		{ID: "Q2", OwnerHands: "the key", Kind: model.KindSecret},
		{ID: "Q3", Triage: &model.QuestionTriage{State: model.TriagePending}},
		{ID: "Q4", Triage: &model.QuestionTriage{State: model.TriageReturned}},
	}
	id := mem.t.ID.Hex()
	agreed := []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}
	one := func(qid, kind string) task.QuestionSettled {
		return task.QuestionSettled{QuestionID: qid, Answer: "Yes.", Kind: kind, Positions: agreed}
	}
	for name, c := range map[string]struct {
		in   []task.QuestionSettled
		want errx.Kind
	}{
		"a secret beside one that is fine": {[]task.QuestionSettled{one("Q1", model.KindInstall), one("Q2", "")}, errx.KindForbidden},
		"still sorted":                     {[]task.QuestionSettled{one("Q3", "")}, errx.KindConflict},
		"went back to its asker":           {[]task.QuestionSettled{one("Q4", "")}, errx.KindConflict},
	} {
		_, err := svc.SettleQuestions(agentCtx(), id, c.in)
		require.Equal(t, c.want, kindOf(t, err), name)
	}
	require.True(t, mem.t.Questions[0].Open(), "every answer is checked before the first is stored")
	require.Empty(t, w.got)

	_, err := svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{one("Q1", model.KindInstall)})
	require.NoError(t, err)
	q := mem.t.Questions[0]
	require.Equal(t, model.AnswerAgreed, q.AnsweredWith)
	var said []string
	for _, p := range q.Positions {
		said = append(said, p.CommentID)
	}
	require.ElementsMatch(t, []string{"a", "against", "b"}, said, "the word against stays, and none is there twice")
	require.NotEmpty(t, q.RecordedBy)
	require.Len(t, w.got, 1)
	require.Equal(t, "s-1", w.got[0].SessionID)
	require.Equal(t, "HERO-9 Q1 answered by two models that agree: Yes.", w.got[0].Text)

	_, err = svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{one("Q1", model.KindInstall)})
	require.Equal(t, errx.KindConflict, kindOf(t, err))
}
