package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func specBack(points ...ReviewPoint) *Comment {
	return &Comment{Review: &Review{Verdict: ReviewBack, Points: points}}
}

func TestSpecChange_Brief(t *testing.T) {
	c := &SpecChange{
		Back:      specBack(ReviewPoint{Likelihood: "now", Severity: "blocker", What: "no day of\nnumbers"}),
		Answers:   []Question{{ID: "Q1", Text: "A point?", AnsweredWith: AnswerAgreed, Answer: "No, DEMO-2 measures it"}},
		Scenarios: []ScenarioChange{{ID: "S2", Action: ScenarioRemoved, By: "alice", Before: "a day passes"}},
	}
	for _, part := range []string{
		"the task as it is now", "- Q1 was answered (two models agreed): No, DEMO-2 measures it The question: A point?",
		"- S2 was removed by alice:\n  removed: \"a day passes\"", "- [blocker] no day of numbers",
	} {
		assert.Contains(t, c.Brief(4000), part)
	}
}

// Only the description changed: the brief shows what it lost, which the task no
// longer does. Another edit reads differently.
func TestSpecChange_BriefQuotesWhatTheDescriptionLost(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	const text = "Stop the queue.\n- Measure 24 hours on production. Write the numbers down.\nNo loops."
	brief := func(edits ...*DescriptionChange) string {
		return (&SpecChange{Back: specBack(ReviewPoint{Likelihood: "now", Severity: "blocker", What: "24 hours are missing"}), Edits: edits}).Brief(1200)
	}
	got := brief(&DescriptionChange{Previous: text, Current: strings.Replace(text, "- Measure 24 hours on production. ", "", 1), AuthorName: "alice", AuthorType: "user"})
	assert.Contains(t, got, "the description was edited by alice (user):\n  removed: \"- Measure 24 hours on production.\"")
	assert.Contains(t, got, "24 hours are missing")

	got = brief(&DescriptionChange{Previous: text, Current: strings.Replace(text, "No loops", "No long loops", 1), AuthorName: "alice", AuthorType: "user"})
	assert.Contains(t, got, `changed: "No loops." to "No long loops."`)
	assert.NotContains(t, got, "Measure 24 hours")

	// Newest first, as the history gives them: the whole way from the first to the last.
	got = brief(&DescriptionChange{Previous: "A. B. C.", Current: "A. C.", ChangedAt: at.Add(time.Hour)}, &DescriptionChange{Previous: "A. B. C. D.", Current: "A. B. C.", ChangedAt: at})
	assert.Contains(t, got, "removed: \"B.\"\n  removed: \"D.\"")
}

// The least room that a caller's brief leaves: a long answer, a long description and
// long points are all there.
func TestSpecChange_BriefSharesTheRoom(t *testing.T) {
	long := strings.Repeat("ї", 5000)
	c := &SpecChange{
		Back:    specBack(ReviewPoint{Likelihood: "now", Severity: "blocker", What: "no numbers " + long}, ReviewPoint{Severity: "nit", What: "a title"}),
		Answers: []Question{{ID: "Q1", Text: long, AnsweredWith: AnswerOwn, Answer: "DEMO-2 measures it " + long}},
		Edits:   []*DescriptionChange{{Previous: "Measure a day " + long, Current: "", AuthorName: "alice"}},
	}
	for _, limit := range []int{1200, 1700, 4000} {
		got := c.Brief(limit)
		assert.LessOrEqual(t, len([]rune(got)), limit)
		for _, part := range []string{"DEMO-2 measures it", "Measure a day", "[blocker] no numbers", "[nit] a title"} {
			assert.Contains(t, got, part, limit)
		}
	}
	for range 40 {
		c.Answers = append(c.Answers, c.Answers[0])
		c.Back.Review.Points = append(c.Back.Review.Points, c.Back.Review.Points[0])
	}
	got := c.Brief(1200)
	assert.LessOrEqual(t, len([]rune(got)), 1200)
	assert.Contains(t, got, "DEMO-2 measures it")
	assert.Contains(t, got, "[blocker] no numbers")
	assert.Equal(t, 2, strings.Count(got, "more that did not fit here"))
}

// What the task does not show any more comes before what it does, and a blocker before
// the rest; a line is cut only when there is no room for it.
func TestSpecChange_BriefOrder(t *testing.T) {
	long := strings.Repeat("a", 560)
	c := &SpecChange{Back: specBack(ReviewPoint{Likelihood: "now", Severity: "blocker", What: long}, ReviewPoint{Severity: "nit", What: "x"}), Edits: []*DescriptionChange{{Previous: "A.", Current: "B."}}}
	assert.Contains(t, c.Brief(4000), long+"\n- [nit] x")

	c.Back.Review.Points = nil
	for range 30 {
		c.Back.Review.Points = append(c.Back.Review.Points, ReviewPoint{Severity: "nit", What: long})
	}
	c.Back.Review.Points = append(c.Back.Review.Points, ReviewPoint{Likelihood: "now", Severity: "blocker", What: "no numbers"})
	c.Edits[0] = &DescriptionChange{Previous: "- a.\n- b.\n- c.\n- d.\n- The token is never logged.", Current: strings.Repeat("- new.\n", 200)}
	got := c.Brief(1200)
	assert.Contains(t, got, "[blocker] no numbers")
	assert.Contains(t, got, `removed: "- The token is never logged."`)
}

func TestChangeOf(t *testing.T) {
	long := strings.Repeat("word ", 200)
	got := changeOf(long+"24 hours "+long, long+"no hours "+long)
	assert.Empty(t, got.came)
	assert.Less(t, len(got.gone[0]), 300)
	assert.Contains(t, got.gone[0], "24 hours")
	assert.Contains(t, got.gone[0], "no hours")

	for _, c := range []struct {
		name, before, after string
		gone, came          []string
	}{
		{"wrapped otherwise", "Measure for a day\nand write it down.", "Measure for a day and\nwrite it down.", []string{"  no words changed"}, nil},
		{"one of two", "A. A.", "A.", []string{`  removed: "A."`}, nil},
		{"out of the task", "## Do\nMeasure.\nStop.\n## Not in this task\n", "## Do\nStop.\n## Not in this task\nMeasure.\n", []string{`  moved: "Measure."`}, nil},
		{"a scenario", "@test\nGiven a\nWhen b\nThen c", "", []string{`  removed: "@test"`, `  removed: "Given a"`, `  removed: "When b"`, `  removed: "Then c"`}, nil},
		{"added", "", "a\n\nb", nil, []string{`"a"`, `"b"`}},
	} {
		got := changeOf(c.before, c.after)
		assert.Equal(t, c.gone, got.gone, c.name)
		assert.Equal(t, c.came, got.came, c.name)
	}
	huge := strings.Repeat("a.\n\n", 3000)
	assert.Len(t, changeOf("x.\n\n"+huge+"y.", "z.\n\n"+huge+"q.").came, 2)
}
