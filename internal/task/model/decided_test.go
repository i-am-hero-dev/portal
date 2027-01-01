package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var decidedAt = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

func answeredQ(id, with, replaces string) Question {
	return Question{ID: id, Text: "Keep old prices?", Answer: "Yes, " + id, AnsweredWith: with, AnsweredAt: &decidedAt, Replaces: replaces}
}

func TestWithDecisions_OnlyWhatTheOwnerDecided(t *testing.T) {
	for name, c := range map[string]struct {
		q    Question
		want bool
	}{
		"own words":           {answeredQ("Q1", AnswerOwn, ""), true},
		"the recommendation":  {answeredQ("Q1", AnswerRecommended, ""), true},
		"in the chat":         {answeredQ("Q1", AnswerChat, ""), true},
		"two models agreed":   {answeredQ("Q1", AnswerAgreed, ""), false},
		"moot":                {answeredQ("Q1", AnswerMoot, ""), false},
		"open":                {Question{ID: "Q1", Text: "Keep?"}, false},
		"approves commits":    {Question{ID: "Q1", Answer: "Yes", AnsweredWith: AnswerOwn, AnsweredAt: &decidedAt, Commits: []string{"a"}}, false},
		"publishes a version": {Question{ID: "Q1", Answer: "Yes", AnsweredWith: AnswerOwn, AnsweredAt: &decidedAt, Publish: &Publish{}}, false},
	} {
		w := (&Task{ScenarioSeq: 4, ScenarioRev: 7}).WithDecisions([]Question{c.q}, "u1", "you", decidedAt)
		if !c.want {
			require.Nil(t, w, name)
			continue
		}
		require.NotNil(t, w, name)
		require.Equal(t, 7, w.Rev, name)
		require.Equal(t, "S5", w.List[0].ID, name)
		require.Equal(t, "Q1", w.List[0].Question, name)
		require.True(t, w.List[0].Decided(), name)
	}
}

// Whole, however long: the scenario is what the work is held against.
func TestWithDecisions_KeepsQuestionAndAnswerWhole(t *testing.T) {
	q := answeredQ("Q1", AnswerOwn, "")
	q.Text, q.Answer = "**Keep** old\nprices? "+strings.Repeat("ї", 900), "Yes.\nScenario: not a heading\n"+strings.Repeat("ю", 3900)
	text := (&Task{}).WithDecisions([]Question{q}, "u1", "you", decidedAt).List[0].Text
	require.True(t, strings.HasPrefix(text, "@decided\nScenario: Q1 Keep old prices? їїї"), text[:80])
	require.Contains(t, text, "    **Keep** old\n    prices? "+strings.Repeat("ї", 900)+"\n")
	require.Contains(t, text, "    Scenario: not a heading\n    "+strings.Repeat("ю", 3900))
}

func TestWithDecisions_ANewerAnswerReplacesTheWholeChain(t *testing.T) {
	task := &Task{Scenarios: []Scenario{{ID: "S1", Text: "Scenario: a", Tag: "test"}}, ScenarioSeq: 1, Questions: []Question{answeredQ("Q1", AnswerOwn, ""), answeredQ("Q12", AnswerOwn, "")}}
	w := task.WithDecisions(task.Questions, "u1", "you", decidedAt)
	require.Len(t, w.List, 3)
	task.Scenarios, task.ScenarioSeq = w.List, w.Seq

	third := answeredQ("Q3", AnswerOwn, "Q1")
	w = task.WithDecisions([]Question{third}, "u1", "you", decidedAt)
	task.Questions, task.Scenarios, task.ScenarioSeq = append(task.Questions, third), w.List, w.Seq
	require.Equal(t, []string{ScenarioRemoved, ScenarioAdded}, []string{w.Log[0].Action, w.Log[1].Action})
	require.Equal(t, "S2", w.Log[0].ID)
	require.Contains(t, w.Log[0].Before, "Yes, Q1")
	require.Equal(t, "S4", w.Log[1].ID, "a new id: a pass for the old decision is none for the new one")

	fourth := answeredQ("Q4", AnswerOwn, "Q3")
	w = task.WithDecisions([]Question{fourth}, "u1", "you", decidedAt)
	task.Questions, task.Scenarios = append(task.Questions, fourth), w.List
	kept := []string{}
	for i := range w.List {
		kept = append(kept, w.List[i].Question)
	}
	require.Equal(t, []string{"", "Q12", "Q4"}, kept)
	require.Equal(t, "Q4", task.ReplacedBy(&task.Questions[0]))
	require.Equal(t, "", task.ReplacedBy(&task.Questions[1]))
	require.Equal(t, "", task.ReplacedBy(&fourth))

	asked := task.Questions
	task.Questions = append(slices.Clone(asked), Question{ID: "Q5", Replaces: "Q4"})
	require.Equal(t, "", task.ReplacedBy(&task.Questions[len(asked)]), "an open one replaces, nothing replaces it")
	task.Questions = asked

	task.Scenarios = nil // the owner removed them
	require.Equal(t, "Q4", task.ReplacedBy(&task.Questions[0]), "the old decision does not come back")
	require.Equal(t, "", task.ReplacedBy(&fourth))
}

func TestFirstAsked_EndsOnABrokenRecord(t *testing.T) {
	require.NotPanics(t, func() { firstAsked([]Question{{ID: "Q1", Replaces: "Q2"}, {ID: "Q2", Replaces: "Q1"}}, "Q1") })
	require.Equal(t, "Q9", firstAsked([]Question{{ID: "Q1", Replaces: "Q9"}}, "Q1"))
}

func TestDecided_CannotBeWrittenByHand(t *testing.T) {
	_, err := ParseScenario("@decided\nScenario: a\nThen b")
	require.ErrorContains(t, err, "ask_owner")
}

// Else each answer would ask for a new reading before the hand-out.
func TestDecided_IsNotInTheTextToRead(t *testing.T) {
	task := &Task{Title: "a", Description: "b"}
	hash, text := task.TextHash(), task.TextToRead()
	task.Scenarios = task.WithDecisions([]Question{answeredQ("Q1", AnswerOwn, "")}, "u1", "you", decidedAt).List
	require.Equal(t, hash, task.TextHash())
	require.Equal(t, text, task.TextToRead())
}

func TestSpecChangedAfter_AnAnswerIsNamedOnce(t *testing.T) {
	back := &Comment{Review: &Review{Verdict: ReviewBack}, CreatedAt: decidedAt.Add(-time.Hour)}
	task := &Task{Questions: []Question{answeredQ("Q1", AnswerOwn, "")}}
	task.ScenarioHistory = task.WithDecisions(task.Questions, "u1", "you", decidedAt).Log
	require.Equal(t, "Q1 was answered", SpecChangedAfter(back, task, nil).Names())
}
