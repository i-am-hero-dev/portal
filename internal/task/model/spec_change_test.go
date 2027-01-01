package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpecChangedAfter(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	before, after := at.Add(-time.Minute), at.Add(time.Minute)
	back := &Comment{CreatedAt: at, Review: &Review{Verdict: ReviewBack}}
	closed := func(q Question) *Task {
		q.ID, q.Answer, q.AnsweredAt = "Q1", "yes", &after
		return &Task{Questions: []Question{q}}
	}
	answered := func(when time.Time) *Task {
		return &Task{Questions: []Question{{ID: "Q1", Answer: "it moves", AnsweredAt: &when}}}
	}
	for name, c := range map[string]struct {
		last  *Comment
		task  *Task
		edits []*DescriptionChange
		want  string
	}{
		"an answer after the back":    {last: back, task: answered(after), want: "Q1 was answered"},
		"an answer before it":         {last: back, task: answered(before)},
		"at the same moment":          {last: back, task: answered(at)},
		"a question that is open":     {last: back, task: &Task{Questions: []Question{{ID: "Q1"}}}},
		"an answer after an ok":       {last: &Comment{CreatedAt: at, Review: &Review{Verdict: ReviewOK}}, task: answered(after)},
		"no verdict":                  {task: answered(after)},
		"a scenario":                  {last: back, task: &Task{ScenarioHistory: []ScenarioChange{{ID: "S1", Action: ScenarioEdited, At: before}, {ID: "S2", Action: ScenarioRemoved, At: after}, {ID: "S3", Action: ScenarioAcceptedLog, At: after}}}, want: "S2 was removed"},
		"a test that a back brought":  {last: back, task: &Task{ScenarioHistory: []ScenarioChange{{ID: "S3", Action: ScenarioAdded, At: after, Review: true}}}},
		"and somebody edited it":      {last: back, task: &Task{ScenarioHistory: []ScenarioChange{{ID: "S3", Action: ScenarioAdded, At: after, Review: true}, {ID: "S3", Action: ScenarioEdited, At: after}}}, want: "S3 was edited"},
		"the description":             {last: back, task: &Task{}, edits: []*DescriptionChange{{ChangedAt: after}, {ChangedAt: before}}, want: "the description was edited"},
		"the description, before":     {last: back, task: &Task{}, edits: []*DescriptionChange{{ChangedAt: before}}},
		"an answer and an edit of it": {last: back, task: answered(after), edits: []*DescriptionChange{{ChangedAt: after}}, want: "Q1 was answered, the description was edited"},
		"a question was dropped":      {last: back, task: closed(Question{AnsweredWith: AnswerMoot})},
		"commits were approved":       {last: back, task: closed(Question{Commits: []string{"a"}})},
		"a library may go out":        {last: back, task: closed(Question{Publish: &Publish{}})},
		"code asked":                  {last: back, task: closed(Question{Ref: SplitRefPrefix + "1"})},
	} {
		got := SpecChangedAfter(c.last, c.task, c.edits)
		if c.want == "" {
			assert.Nil(t, got, name)
			continue
		}
		require.NotNil(t, got, name)
		assert.Equal(t, c.want, got.Names(), name)
	}
}
