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
	"iamhero.dev/pkg/utc"
)

func decidedFixture(t *testing.T, qs ...model.Question) (*TaskService, *questionMem, string) {
	t.Helper()
	svc, mem := newQuestionFixture(t)
	mem.t.Questions, mem.t.QuestionSeq = qs, len(qs)
	return svc, mem, mem.t.ID.Hex()
}

func openQ(id, replaces string) model.Question {
	return model.Question{ID: id, Text: "Color of " + id + "?", Recommended: "Blue", Replaces: replaces}
}

// decidedOf lists the decided scenarios as "S2=Q1".
func decidedOf(t *model.Task) []string {
	out := []string{}
	for i := range t.Scenarios {
		if s := &t.Scenarios[i]; s.Decided() {
			out = append(out, s.ID+"="+s.Question)
		}
	}
	return out
}

func TestDecided_EveryWayTheOwnerAnswers(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""), openQ("Q2", ""), openQ("Q3", ""))
	_, _, err := svc.AnswerQuestions(testCtx(), id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Answer: "Green"}})
	require.NoError(t, err)
	_, err = svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{{QuestionID: "Q3", Answer: "Red"}})
	require.NoError(t, err)
	_, _, err = svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Size?", Answer: "Big"}})
	require.NoError(t, err)
	require.Equal(t, []string{"S1=Q1", "S2=Q2", "S3=Q3", "S4=Q4"}, decidedOf(mem.t))
	require.Contains(t, mem.t.Scenarios[0].Text, "Blue")
	require.Equal(t, "you", mem.t.Scenarios[0].AuthorName)
	require.NotEqual(t, "you", mem.t.Scenarios[2].AuthorName, "an agent wrote it down")
}

func TestDecided_TwoAnswersAtOnce(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	mem.meanwhile = func() {
		_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
		require.NoError(t, err)
	}
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Red", false)
	require.Equal(t, errx.KindConflict, kindOf(t, err))
	require.Equal(t, []string{"S1=Q1"}, decidedOf(mem.t))
	require.Contains(t, mem.t.Scenarios[0].Text, "Green")
}

func TestDecided_TheScenariosChangedMeanwhile(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	mem.meanwhile = func() {
		_, err := svc.SetScenarios(testCtx(), id, []task.ScenarioInput{{Text: scenA}})
		require.NoError(t, err)
	}
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.NoError(t, err)
	require.Equal(t, []string{"S1", "S2"}, scenarioIDs(mem.t.Scenarios))
	require.Equal(t, []string{"S2=Q1"}, decidedOf(mem.t))
}

func TestDecided_AFailedWriteLeavesNothing(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""), openQ("Q2", ""))
	mem.failAnswerOn = "Q2"
	_, _, err := svc.AnswerQuestions(testCtx(), id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Accept: true}})
	require.Error(t, err)
	require.Equal(t, []string{"S1=Q1"}, decidedOf(mem.t), "what was stored has its scenario, the other has neither")
	require.True(t, mem.t.Questions[1].Open())
}

func TestDecided_NoAgentTakesItOut(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	_, err := svc.SetScenarios(testCtx(), id, []task.ScenarioInput{{Text: scenA}})
	require.NoError(t, err)
	old := []task.ScenarioInput{{ID: "S1", Text: scenA}} // what an agent read before the answer
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.NoError(t, err)
	text := mem.t.Scenarios[1].Text

	_, err = svc.SetScenarios(agentCtx(), id, append(old, task.ScenarioInput{Text: scenB}))
	requireForbidden(t, err, "S2 is the owner's answer to Q1")
	_, err = svc.SetScenarios(agentCtx(), id, append(old, task.ScenarioInput{ID: "S2", Text: text + " or not"}))
	requireForbidden(t, err, "S2 is the owner's answer to Q1")
	_, err = svc.SetScenarios(testCtx(), id, append(old, task.ScenarioInput{ID: "S2", Text: text + " or not"}))
	requireForbidden(t, err, "S2 is the owner's answer to Q1")
	_, err = svc.SetScenarios(agentCtx(), id, append(old, task.ScenarioInput{ID: "S2", Text: text}, task.ScenarioInput{ID: "S2", Text: text}))
	require.Error(t, err, "the same id twice")

	got, err := svc.SetScenarios(agentCtx(), id, append(old, task.ScenarioInput{ID: "S2", Text: text}, task.ScenarioInput{Text: scenB}))
	require.NoError(t, err)
	require.Equal(t, []string{"S1", "S2", "S3"}, scenarioIDs(got.Scenarios))
	require.Equal(t, "Q1", got.Scenarios[1].Question)

	got, err = svc.SetScenarios(testCtx(), id, old)
	require.NoError(t, err, "the owner may")
	require.Equal(t, []string{"S1"}, scenarioIDs(got.Scenarios))
}

func TestDecided_TheLastAnswerStands(t *testing.T) {
	for _, order := range [][]string{{"Q2", "Q3"}, {"Q3", "Q2"}} {
		svc, mem, id := decidedFixture(t, openQ("Q1", ""), openQ("Q2", "Q1"), openQ("Q3", "Q1"))
		for _, q := range append([]string{"Q1"}, order...) {
			_, _, err := svc.AnswerQuestion(testCtx(), id, q, "Color "+q, false)
			require.NoError(t, err)
		}
		require.Equal(t, []string{"S3=" + order[1]}, decidedOf(mem.t))
		require.Len(t, mem.t.ScenarioHistory, 5, "three came in, two went out")
	}
}

func TestDecided_ModelsDoNotReplaceTheOwner(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""), openQ("Q2", "Q1"))
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.NoError(t, err)
	agreed := []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}
	_, _, err = svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Color?", Answer: "Red", Positions: agreed, Replaces: "Q1"}})
	require.Equal(t, errx.KindForbidden, kindOf(t, err))
	_, err = svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{{QuestionID: "Q2", Answer: "Red", Positions: agreed}})
	require.Equal(t, errx.KindForbidden, kindOf(t, err))
	require.Equal(t, []string{"S1=Q1"}, decidedOf(mem.t))

	for _, bad := range []string{"Q2", "Q", "Q11", "q1"} { // open, or none
		_, _, err = svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Color?", Replaces: bad}})
		require.Equal(t, errx.KindValidation, kindOf(t, err), bad)
	}
}

func TestDecided_AnOldAnswerHasNoScenario(t *testing.T) {
	now := utc.Now()
	old := model.Question{ID: "Q1", Text: "Color?", Answer: "Blue", AnsweredWith: model.AnswerOwn, AnsweredAt: &now}
	svc, mem, id := decidedFixture(t, old)
	_, _, err := svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Color?", Answer: "Red", Replaces: "Q1"}})
	require.NoError(t, err)
	require.Equal(t, []string{"S1=Q2"}, decidedOf(mem.t))
	require.Equal(t, "Q2", mem.t.ReplacedBy(&mem.t.Questions[0]))
}

func TestDecided_TheLimitIsForWrittenOnes(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	many := make([]task.ScenarioInput, model.MaxScenarios)
	for i := range many {
		many[i].Text = scenA
	}
	_, err := svc.SetScenarios(testCtx(), id, many)
	require.NoError(t, err)
	_, _, err = svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.NoError(t, err)
	all := make([]task.ScenarioInput, 0, len(mem.t.Scenarios)+1)
	for i := range mem.t.Scenarios {
		all = append(all, task.ScenarioInput{ID: mem.t.Scenarios[i].ID, Text: mem.t.Scenarios[i].Text})
	}
	_, err = svc.SetScenarios(testCtx(), id, all)
	require.NoError(t, err)
	_, err = svc.SetScenarios(testCtx(), id, append(all, task.ScenarioInput{Text: scenB}))
	require.Equal(t, errx.KindValidation, kindOf(t, err))
}

// Words from a chat are not a way around the guard for whoever did the work.
func TestDecided_TheHolderDoesNotReplaceIt(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""), openQ("Q2", "Q1"))
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.NoError(t, err)
	holder := actor.FromContext(agentCtx(), "tenant")
	mem.t.Claim = &model.Claim{ActorID: holder.ID, ActorType: string(holder.Type), ActorName: holder.Name, ExpiresAt: utc.Now().Add(time.Hour)}
	red := []task.QuestionInput{{Text: "Color?", Answer: "Red", Replaces: "Q1"}}
	_, _, err = svc.AskQuestions(agentCtx(), id, red)
	require.Equal(t, errx.KindForbidden, kindOf(t, err))
	_, err = svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{{QuestionID: "Q2", Answer: "Red"}})
	require.Equal(t, errx.KindForbidden, kindOf(t, err))
	require.Equal(t, []string{"S1=Q1"}, decidedOf(mem.t))

	_, _, err = svc.AskQuestions(agentCtx(), id, []task.QuestionInput{{Text: "Color?", Replaces: "Q1"}})
	require.NoError(t, err, "it may ask")
	mem.t.Claim = nil
	_, _, err = svc.AskQuestions(agentCtx(), id, red)
	require.NoError(t, err, "a session that did no work on it may write down what the owner said")
	require.Equal(t, []string{"S2=Q4"}, decidedOf(mem.t))
}

// The owner answers between the check and the write of what two models agreed on.
func TestDecided_TheOwnerAnswersBeforeTheModelsAreStored(t *testing.T) {
	now := utc.Now()
	agreed := []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}
	svc, mem, id := decidedFixture(t, model.Question{ID: "Q1", Text: "Color?", Answer: "Blue", AnsweredWith: model.AnswerAgreed, AnsweredAt: &now}, openQ("Q2", "Q1"), openQ("Q3", "Q1"))
	mem.meanwhile = func() {
		_, _, err := svc.AnswerQuestion(testCtx(), id, "Q2", "Green", false)
		require.NoError(t, err)
	}
	_, err := svc.SettleQuestions(agentCtx(), id, []task.QuestionSettled{{QuestionID: "Q3", Answer: "Red", Positions: agreed}})
	require.Equal(t, errx.KindForbidden, kindOf(t, err))
	require.True(t, mem.t.Questions[2].Open())
	require.Equal(t, []string{"S1=Q2"}, decidedOf(mem.t))
}

func TestDecided_TheIDAloneKeepsIt(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green\r\nor blue", false)
	require.NoError(t, err)
	text := mem.t.Scenarios[0].Text
	require.NotContains(t, text, "\r")
	for _, sent := range []string{"", text, strings.ReplaceAll(text, "\n", "\r\n")} {
		got, err := svc.SetScenarios(agentCtx(), id, []task.ScenarioInput{{ID: "S1", Text: sent}})
		require.NoError(t, err)
		require.Equal(t, text, got.Scenarios[0].Text)
	}
}

func TestDecided_AListThatNeverRestsEndsInAConflict(t *testing.T) {
	svc, mem, id := decidedFixture(t, openQ("Q1", ""))
	n := 0
	var again func()
	again = func() { n++; mem.t.ScenarioRev++; mem.meanwhile = again }
	mem.meanwhile = again
	_, _, err := svc.AnswerQuestion(testCtx(), id, "Q1", "Green", false)
	require.Equal(t, errx.KindConflict, kindOf(t, err))
	require.Equal(t, maxAnswerTries, n)
	require.True(t, mem.t.Questions[0].Open())
}

// decide stores what an answer does to the scenarios, on the condition of the storage.
func (m *questionMem) decide(w *model.ScenarioWrite) error {
	if w == nil {
		return nil
	}
	if w.Rev != m.t.ScenarioRev {
		return errx.Conflict("the scenarios changed")
	}
	m.t.Scenarios, m.t.ScenarioSeq, m.t.ScenarioRev = w.List, w.Seq, w.Rev+1
	m.t.ScenarioHistory = append(m.t.ScenarioHistory, w.Log...)
	return nil
}

func (m *questionMem) SetScenarios(_ context.Context, _ bson.ObjectID, prevRev int, list []model.Scenario, seq int, log []model.ScenarioChange) error {
	return m.decide(&model.ScenarioWrite{Rev: prevRev, List: list, Seq: seq, Log: log})
}
