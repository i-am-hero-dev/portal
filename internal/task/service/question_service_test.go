package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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
	// meanwhile runs once, between the read of the task and the next write.
	meanwhile func()
}

func (m *questionMem) AddQuestions(_ context.Context, _ bson.ObjectID, prevSeq int, qs []model.Question, seq int, w *model.ScenarioWrite) error {
	if err := m.decide(w); err != nil {
		return err
	}
	if m.t.QuestionSeq != prevSeq {
		return errx.Conflict("changed meanwhile")
	}
	m.t.Questions, m.t.QuestionSeq = append(m.t.Questions, qs...), seq
	return nil
}

func (m *questionMem) AnswerQuestion(_ context.Context, _ bson.ObjectID, qid, answer, with string, at time.Time, w *model.ScenarioWrite) error {
	if f := m.meanwhile; f != nil {
		m.meanwhile = nil
		f()
	}
	if qid == m.failAnswerOn {
		return errx.Conflict("storage down")
	}
	for i := range m.t.Questions {
		if q := &m.t.Questions[i]; q.ID == qid && q.Open() {
			if err := m.decide(w); err != nil {
				return err
			}
			q.Answer, q.AnsweredWith, q.AnsweredAt = answer, with, &at
			return nil
		}
	}
	return errx.Conflict("already answered")
}

func (m *questionMem) SettleQuestion(ctx context.Context, id bson.ObjectID, qid string, a *model.SettledAnswer, with string, at time.Time, w *model.ScenarioWrite) error {
	if err := m.AnswerQuestion(ctx, id, qid, a.Answer, with, at, w); err != nil {
		return err
	}
	q := findQuestion(m.t, qid)
	q.Kind, q.Positions, q.RecordedBy = a.Kind, a.Positions, a.By
	return nil
}

func (m *questionMem) CloseSplitOffer(ctx context.Context, id bson.ObjectID, qid, answer string, at time.Time) error {
	return m.AnswerQuestion(ctx, id, qid, answer, model.AnswerMoot, at, nil)
}

func (m *questionMem) CloseMergeQuestion(ctx context.Context, id bson.ObjectID, qid, answer string, at time.Time) error {
	return m.AnswerQuestion(ctx, id, qid, answer, model.AnswerMoot, at, nil)
}

func (m *questionMem) CloseCancelledQuestion(ctx context.Context, id bson.ObjectID, qid, answer, _ string, at time.Time) error {
	return m.AnswerQuestion(ctx, id, qid, answer, model.AnswerMoot, at, nil)
}

func (m *questionMem) ListWithOpenQuestions(context.Context) ([]*model.Task, error) {
	return []*model.Task{m.t}, nil
}

func (m *questionMem) CountOpenQuestions(context.Context) (int, error) {
	return m.t.OpenQuestions(), nil
}

func (m *questionMem) SettleQuestionTriage(_ context.Context, _ bson.ObjectID, qid string, to *model.QuestionTriage) (bool, error) {
	for i := range m.t.Questions {
		if q := &m.t.Questions[i]; q.ID == qid && q.InTriage() {
			q.Triage = to
			return true, nil
		}
	}
	return false, nil
}

func (m *questionMem) TakeReturnedQuestion(_ context.Context, _ bson.ObjectID, qid string, at time.Time) (bool, error) {
	q := findQuestion(m.t, qid)
	if q == nil || !q.Returned() {
		return false, nil
	}
	q.Triage.State, q.Triage.TakenAt = model.TriageOwner, &at
	return true, nil
}

func (m *questionMem) ListWithReturnedQuestions(context.Context) ([]*model.Task, error) {
	return []*model.Task{m.t}, nil
}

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

	_, added, err := svc.AskQuestions(agent, id, []task.QuestionInput{{Text: " Repo or vault? ", Why: "public mirror", Recommended: "repo", Tried: " the docs "}, {Text: "Caps?"}})
	require.NoError(t, err)
	require.Equal(t, "Q1", added[0].ID)
	require.Equal(t, "Q2", added[1].ID)
	require.Equal(t, "Repo or vault?", added[0].Text, "trimmed")
	require.Equal(t, "the docs", added[0].Tried)
	require.Equal(t, "Claude", added[0].AskedBy)
	_, added, err = svc.AskQuestions(agent, id, []task.QuestionInput{{Text: "Third"}})
	require.NoError(t, err)
	require.Equal(t, "Q3", added[0].ID, "ids continue")

	for _, bad := range [][]task.QuestionInput{nil, {{Text: "  "}}, {{Text: strings.Repeat("x", model.MaxQuestionChars+1)}},
		{{Text: "A?", Tried: strings.Repeat("x", model.MaxQuestionTriedChars+1)}}, {{Text: "Ship?", Commits: []string{"a"}}},
		{{Text: "Ship?", Recommended: "yes", Answer: "yes", Commits: []string{"a"}}}, {{Text: "Ship?", Recommended: "yes", Commits: make([]string, model.MaxQuestionCommits+1)}}, make([]task.QuestionInput, model.MaxQuestionsPerAsk+1)} {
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
		{Text: "Pause between retries?", Recommended: "90 min", Answer: " 120 min, first try at once "},
		{Text: "Still open?"},
		{Text: "Blue?", Answer: "blue", Positions: []model.Position{{Model: "Claude"}, {Model: "Codex"}}},
	})
	require.NoError(t, err)
	require.False(t, added[0].Open())
	require.Equal(t, "120 min, first try at once", added[0].Answer)
	require.Equal(t, model.AnswerChat, added[0].AnsweredWith)
	require.True(t, added[1].Open())
	require.Equal(t, model.AnswerAgreed, added[2].AnsweredWith, "two models agreed: not the owner's word")
	require.Equal(t, 1, mem.t.OpenQuestions())

	_, _, err = svc.AskQuestions(agent, id, []task.QuestionInput{{Text: "Long?", Answer: strings.Repeat("x", model.MaxQuestionAnswerChars+1)}})
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindValidation, de.Kind())
}

// A batch that fails part way is an error, and the answers stored before the
// failure stay stored.
func TestAnswerQuestions_PartialBatchKeepsTheStoredAnswers(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "a?", Recommended: "yes"}, {Text: "b?", Recommended: "yes"}})
	require.NoError(t, err)
	mem.failAnswerOn = "Q2"

	_, _, err = svc.AnswerQuestions(owner, id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Accept: true}})
	require.Error(t, err)
	assert.NotNil(t, mem.t.Questions[0].AnsweredAt)
	assert.Nil(t, mem.t.Questions[1].AnsweredAt)
}

// An answer to an old split proposal is only stored: no subtask is made.
func TestAnswerQuestion_OldSplitProposalIsOnlyStored(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	owner := testCtx()
	id := mem.t.ID.Hex()
	_, _, err := svc.AskQuestions(owner, id, []task.QuestionInput{{Text: "split?", Recommended: "do", Ref: "tiersplit:g1"}})
	require.NoError(t, err)
	_, _, err = svc.AnswerQuestion(owner, id, "Q1", "", true)
	require.NoError(t, err)
	assert.Equal(t, model.AnswerRecommended, mem.t.Questions[0].AnsweredWith)
}

func TestQuestions_AcceptKeepsMarkdown(t *testing.T) {
	svc, mem := newQuestionFixture(t)
	id, rec := mem.t.ID.Hex(), "Yes, **both**:\n\n- [one](https://example.com)\n- DEMO-1 & <b>"
	_, _, err := svc.AskQuestions(testCtx(), id, []task.QuestionInput{{Text: "Which?", Recommended: rec}})
	require.NoError(t, err)
	_, q, err := svc.AnswerQuestion(testCtx(), id, "Q1", "", true)
	require.NoError(t, err)
	require.Equal(t, rec, q.Answer)
}

func TestDescribeQuestions_NoMarkdownSigns(t *testing.T) {
	got := describeQuestions([]model.Question{{ID: "Q1", Text: "**Keep** [the prices](https://example.com/a/long/address)?"}})
	require.Equal(t, "Q1 (Keep the prices?)", got)
}
