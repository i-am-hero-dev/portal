package model

import (
	"slices"
	"strings"
)

// SpecChange is what changed in the text of a task after a commit was sent
// back: a point of that back may have moved out, with nothing to commit.
type SpecChange struct {
	Back *Comment
	// Answers are the questions that were answered since, by the owner or by two models.
	Answers []Question
	// Scenarios are those added, edited or removed since, but for decided ones: Answers has them.
	Scenarios []ScenarioChange
	// Edits are those of the description since.
	Edits []*DescriptionChange
}

// SpecChangedAfter is what changed since the verdict last, nil when that is no back or
// nothing did.
func SpecChangedAfter(last *Comment, t *Task, edits []*DescriptionChange) *SpecChange {
	if last == nil || last.Review == nil || last.Review.Verdict != ReviewBack {
		return nil
	}
	since := last.CreatedAt
	c := &SpecChange{Back: last}
	for i := range t.Questions {
		if q := &t.Questions[i]; q.decides() && q.AnsweredAt.After(since) {
			c.Answers = append(c.Answers, *q)
		}
	}
	for _, s := range t.ScenarioHistory {
		if s.Review { // a back brings its own tests: what the task asks for did not change
			continue
		}
		if s.Question == "" && s.At.After(since) && slices.Contains([]string{ScenarioAdded, ScenarioEdited, ScenarioRemoved}, s.Action) {
			c.Scenarios = append(c.Scenarios, s)
		}
	}
	for _, e := range edits {
		if e.ChangedAt.After(since) {
			c.Edits = append(c.Edits, e)
		}
	}
	if len(c.Answers) == 0 && len(c.Scenarios) == 0 && len(c.Edits) == 0 {
		return nil
	}
	return c
}

// decides: the answer may say what the task asks for. One that closed the question, or
// that approves commits or a publication, does not; nor is one that code asked about.
func (q *Question) decides() bool {
	return q.Answer != "" && q.AnsweredAt != nil && q.AnsweredWith != AnswerMoot && q.Ref == "" && len(q.Commits) == 0 && q.Publish == nil
}

// Names says in one line what changed: "Q1 was answered, S2 was edited".
func (c *SpecChange) Names() string {
	var parts []string
	for i := range c.Answers {
		parts = append(parts, c.Answers[i].ID+" was answered")
	}
	for i := range c.Scenarios {
		parts = append(parts, c.Scenarios[i].ID+" was "+c.Scenarios[i].Action)
	}
	if len(c.Edits) > 0 {
		parts = append(parts, "the description was edited")
	}
	slices.Sort(parts)
	return strings.Join(slices.Compact(parts), ", ")
}
