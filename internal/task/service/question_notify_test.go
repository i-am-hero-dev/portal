package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// recWatcher records the changes the agent inbox would hear about.
type recWatcher struct{ got []task.Change }

func (r *recWatcher) TaskChanged(_ context.Context, c task.Change) { r.got = append(r.got, c) }

func newNotifyFixture(t *testing.T) (*TaskService, *questionMem, *recWatcher) {
	t.Helper()
	svc, mem := newQuestionFixture(t)
	mem.t.Key = "HERO-9"
	w := &recWatcher{}
	svc.watcher = w
	return svc, mem, w
}

func TestQuestions_AskStoresSessionID(t *testing.T) {
	svc, mem, _ := newNotifyFixture(t)
	agent := actor.Set(testCtx(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	_, added, err := svc.AskQuestions(agent, mem.t.ID.Hex(), []task.QuestionInput{{Text: "A?", SessionID: " s-1 "}})
	require.NoError(t, err)
	require.Equal(t, "s-1", added[0].SessionID)

	_, _, err = svc.AskQuestions(agent, mem.t.ID.Hex(), []task.QuestionInput{{Text: "B?", SessionID: strings.Repeat("x", model.MaxSessionIDChars+1)}})
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindValidation, de.Kind())
}

// The owner's answer is announced with the asking session and the
// "<KEY> <Qn> answered: …" line.
func TestQuestions_AnswerNotifiesAskingSession(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "A?", Recommended: "yes", SessionID: "s-1"}})
	require.NoError(t, err)
	require.Empty(t, w.got, "asking tells nobody")

	_, _, err = svc.AnswerQuestion(owner, id, "Q1", "", true)
	require.NoError(t, err)
	require.Len(t, w.got, 1)
	require.Equal(t, task.ChangeAnswer, w.got[0].Kind)
	require.Equal(t, "s-1", w.got[0].SessionID)
	require.Equal(t, "HERO-9 Q1 answered: yes", w.got[0].Text)
}

// Several answers saved at once: one change per asking session, listing them.
func TestQuestions_AnswerManyOneMessagePerSession(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{
		{Text: "A?", SessionID: "s-1"}, {Text: "B?", SessionID: "s-1"}, {Text: "C?"},
	})
	require.NoError(t, err)

	_, done, err := svc.AnswerQuestions(owner, id, []task.QuestionAnswer{
		{QuestionID: "Q1", Answer: "one"}, {QuestionID: "Q2", Answer: "two"}, {QuestionID: "Q3", Answer: "three"},
	})
	require.NoError(t, err)
	require.Len(t, done, 3)
	require.Len(t, w.got, 2)
	require.Equal(t, "s-1", w.got[0].SessionID)
	require.Equal(t, "HERO-9 Q1 answered: one\nHERO-9 Q2 answered: two", w.got[0].Text)
	require.Empty(t, w.got[1].SessionID, "no asking session: the holder or last session")
	require.Equal(t, "HERO-9 Q3 answered: three", w.got[1].Text)
}

// A bad answer in the batch stores and announces nothing.
func TestQuestions_AnswerManyChecksBeforeStoring(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "A?"}, {Text: "B?"}})
	require.NoError(t, err)
	_, _, err = svc.AnswerQuestions(owner, id, []task.QuestionAnswer{{QuestionID: "Q1", Answer: "ok"}, {QuestionID: "Q2", Answer: " "}})
	require.Error(t, err)
	require.Empty(t, w.got)
	require.True(t, mem.t.Questions[0].Open(), "the first answer was not stored")
}

// An answer an agent recorded from the chat when asking is not sent back.
func TestQuestions_AgentRecordedAnswerNotSent(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	agent := actor.Set(testCtx(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	_, _, err := svc.AskQuestions(agent, mem.t.ID.Hex(), []task.QuestionInput{{Text: "A?", Answer: "yes, from chat", SessionID: "s-1"}})
	require.NoError(t, err)
	require.Empty(t, w.got)
}

func TestQuestions_LongAnswerIsCutInTheMessage(t *testing.T) {
	svc, mem, w := newNotifyFixture(t)
	owner := testCtx()
	_, _, err := svc.AskQuestions(owner, mem.t.ID.Hex(), []task.QuestionInput{{Text: "A?"}})
	require.NoError(t, err)
	_, _, err = svc.AnswerQuestion(owner, mem.t.ID.Hex(), "Q1", strings.Repeat("я", 3000), false)
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(w.got[0].Text, "…"))
	require.Less(t, len([]rune(w.got[0].Text)), 900)
	require.Len(t, []rune(mem.t.Questions[0].Answer), 3000, "the task keeps the whole answer")
}

// A change made with WithoutNotice never reaches the watcher: the answer's
// comment must not repeat the answer message.
func TestNotify_SuppressedContextSkipsWatcher(t *testing.T) {
	w := &recWatcher{}
	notify(task.WithoutNotice(context.Background()), w, task.Change{Kind: task.ChangeComment, Text: "x"})
	require.Empty(t, w.got)
	notify(context.Background(), w, task.Change{Kind: task.ChangeComment, Text: "x"})
	require.Len(t, w.got, 1)
}
