package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// fakeTriage records what was started.
type fakeTriage struct {
	started []string
	err     error
}

func (f *fakeTriage) StartTriage(_ context.Context, _ string, ids []string) error {
	f.started = append(f.started, ids...)
	return f.err
}

func TestTriage_OffAsksTheOwnerAtOnce(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	_, added, err := svc.AskQuestions(agentCtx(), mem.t.ID.Hex(), []task.QuestionInput{{Text: "Which order?"}})
	require.NoError(t, err)
	require.Nil(t, added[0].Triage)
	require.True(t, mem.t.Questions[0].WaitsForOwner())
}

func TestTriage_OnlyAnAgentsOpenQuestionIsSorted(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	f := &fakeTriage{}
	svc.SetQuestionTriage(f)
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Which order?"}, {Text: "Gap?", Answer: "2 h"}, {Text: "Split?", Ref: model.SplitRefPrefix + "g"},
		{Text: "Ship it?", Recommended: "Approve", Commits: []string{"a1b2c3d4"}}, {Text: "Blue?", Positions: []model.Position{{Model: "Claude"}, {Model: "Codex"}}}})
	require.NoError(t, err)
	_, _, err = svc.AskQuestions(testCtx(), id, []task.QuestionInput{{Text: "The owner asks"}})
	require.NoError(t, err)

	require.Equal(t, []string{"Q1"}, f.started)
	require.True(t, mem.t.Questions[0].InTriage())
	require.Equal(t, 4, mem.t.OpenQuestions(), "the split offer, the commits only the owner can approve, the one two models disagree on and the owner's own; the sorted one is not in the inbox yet")
}

// A sorted question cannot be withdrawn or ended, so one that asks for a merge is not sorted.
func TestAskQuestions_NoTriageForAMerge(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	f := &fakeTriage{}
	svc.SetQuestionTriage(f)
	_, added, err := svc.AskQuestions(agentCtx(), mem.t.ID.Hex(), []task.QuestionInput{{Text: "Merge it?", MergePR: &model.PullRef{Repo: "acme/app", Number: 12}}})
	require.NoError(t, err)
	require.False(t, added[0].InTriage())
	require.Empty(t, f.started)
	require.True(t, mem.t.Questions[0].WaitsForOwner())
}

func TestTriage_NotStartedGoesToTheOwner(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	svc.SetQuestionTriage(&fakeTriage{err: errors.New("temporal is down")})
	_, added, err := svc.AskQuestions(agentCtx(), mem.t.ID.Hex(), []task.QuestionInput{{Text: "a"}, {Text: "b"}})
	require.NoError(t, err)
	require.False(t, added[0].InTriage(), "the agent is not told that it may come back")
	require.Equal(t, 2, mem.t.OpenQuestions())
	require.Equal(t, model.TriageSkipped, mem.t.Questions[1].Triage.Decision)
}

// A question in triage blocks done, one returned to the agent does not, and
// neither can be answered.
func TestTriage_DoneAndAnswers(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	svc.SetQuestionTriage(&fakeTriage{})
	id := mem.t.ID.Hex()
	mem.t.Key = "DEMO-1"
	_, _, err := svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Which order?", Recommended: "style first"}})
	require.NoError(t, err)
	require.ErrorContains(t, svc.checkQuestionsAnswered(mem.t), "Q1 is still being sorted")
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q1", "", true)
	require.ErrorContains(t, err, "still being sorted")

	w := &recWatcher{}
	svc.watcher = w
	q, err := svc.SettleTriage(testCtx(), id, "Q1", &model.QuestionTriage{State: model.TriageReturned, Decision: model.TriageSelf, Reason: "Run both orders."})
	require.NoError(t, err)
	require.True(t, q.Returned())
	require.NoError(t, svc.checkQuestionsAnswered(mem.t))
	require.Zero(t, mem.t.OpenQuestions())
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q1", "", true)
	require.ErrorContains(t, err, "went back to the agent")

	require.NoError(t, svc.TellReturned(testCtx(), id, "Q1"))
	require.Len(t, w.got, 1)
	require.Equal(t, task.ChangeReturned, w.got[0].Kind)
	require.Contains(t, w.got[0].Text, "DEMO-1 Q1 did not go to the owner")
	require.Contains(t, w.got[0].Text, "Run both orders. Continue with your recommendation")

	// A late second result changes nothing.
	q, err = svc.SettleTriage(testCtx(), id, "Q1", &model.QuestionTriage{State: model.TriageOwner})
	require.NoError(t, err)
	require.True(t, q.Returned())
}

// The triage runs without a request, so the question itself has to say whose
// agent asked it.
func TestTriage_ReturnedNamesTheAskersPerson(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	svc.SetQuestionTriage(&fakeTriage{})
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(actor.WithOwner(agentCtx(), "bob"), id, []task.QuestionInput{{Text: "Which order?"}})
	require.NoError(t, err)
	_, err = svc.SettleTriage(testCtx(), id, "Q1", &model.QuestionTriage{State: model.TriageReturned, Decision: model.TriageSelf, Reason: "Run both."})
	require.NoError(t, err)

	w := &ownerWatcher{}
	svc.watcher = w
	require.NoError(t, svc.TellReturned(testCtx(), id, "Q1"))
	require.Equal(t, []string{"bob"}, w.owners)
}

type ownerWatcher struct{ owners []string }

func (w *ownerWatcher) TaskChanged(ctx context.Context, _ task.Change) {
	w.owners = append(w.owners, actor.Owner(ctx))
}

// The owner takes a returned question back: it is open like any other, blocks
// done and can be answered. An agent cannot, and a second press changes nothing.
func TestTakeQuestion_IsTheOwnersAgain(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	id := mem.t.ID.Hex()
	mem.t.Key, mem.t.Status = "DEMO-1", "todo"
	mem.t.Questions = []model.Question{{ID: "Q1", Text: "Which order?", Recommended: "style first",
		Triage: &model.QuestionTriage{State: model.TriageReturned, Decision: model.TriageSelf, Reason: "Run both."}}}

	require.ErrorContains(t, svc.TakeQuestion(agentCtx(), id, "Q1"), "only the owner")
	require.ErrorContains(t, svc.TakeQuestion(testCtx(), id, "Q7"), "no question Q7")
	mem.t.Status = "done"
	require.ErrorContains(t, svc.TakeQuestion(testCtx(), id, "Q1"), "DEMO-1 is closed")
	mem.t.Status = "todo"
	require.Zero(t, mem.t.OpenQuestions())

	require.NoError(t, svc.TakeQuestion(testCtx(), id, "Q1"))
	q := &mem.t.Questions[0]
	require.True(t, q.WaitsForOwner())
	require.Equal(t, 1, mem.t.OpenQuestions())
	require.Equal(t, "Run both.", q.Triage.Reason, "why it was sent back stays")
	require.NotNil(t, q.Triage.TakenAt)
	require.Error(t, svc.checkQuestionsAnswered(mem.t))
	require.ErrorContains(t, svc.TakeQuestion(testCtx(), id, "Q1"), "not with the agent any more")
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "", true)
	require.NoError(t, err)
}
