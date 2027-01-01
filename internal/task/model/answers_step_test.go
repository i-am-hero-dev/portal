package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAnswersStep(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	a := func(id, result, by string) ScenarioResult { return ScenarioResult{ID: id, Result: result, By: by} }
	report := func(m int, answers ...ScenarioResult) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentReport, CreatedAt: at(m), Report: &Report{Scenarios: answers}}
	}
	from := func(c *Comment) *AnswersReport { return &AnswersReport{ID: c.ID, At: c.CreatedAt} }
	older, newer := report(1, a("S1", "pass", ""), a("S3", "pass", "")), report(5, a("S1", "fail", ""), a("S2", "pass", ""))
	same := report(5, a("S1", "pass", ""))
	judged := func(id string, m int) ScenarioVerdict { return ScenarioVerdict{ID: id, At: at(m)} }
	for name, c := range map[string]struct {
		task     Task
		now      []ScenarioResult
		report   *Comment
		comments []*Comment
		all      bool
		archive  []string
	}{
		"the first report":           {report: older, comments: []*Comment{older}, all: true},
		"the first answers are oks":  {now: []ScenarioResult{a("S1", "pass", "bot")}},
		"the report is there":        {task: Task{AnswersReport: from(newer), LastAnswers: newer.Report.Scenarios}, now: []ScenarioResult{a("S1", "pass", "bot")}, report: newer, comments: []*Comment{older, newer}},
		"a newer report":             {task: Task{AnswersReport: from(older), LastAnswers: older.Report.Scenarios}, report: newer, comments: []*Comment{older, newer}, all: true},
		"a newer one, the old gone":  {task: Task{AnswersReport: from(older), LastAnswers: older.Report.Scenarios}, report: newer, comments: []*Comment{newer}, all: true},
		"a newer one, one time":      {task: Task{AnswersReport: from(same), LastAnswers: same.Report.Scenarios}, report: newer, comments: []*Comment{same, newer}, all: true},
		"deleted, one time":          {task: Task{AnswersReport: from(newer), LastAnswers: newer.Report.Scenarios}, now: same.Report.Scenarios, report: same, comments: []*Comment{same}, archive: []string{"S1", "S2"}},
		"deleted, an older one left": {task: Task{AnswersReport: from(newer), LastAnswers: newer.Report.Scenarios}, now: older.Report.Scenarios, report: older, comments: []*Comment{older}, archive: []string{"S1", "S2", "S3"}},
		"deleted, none left":         {task: Task{AnswersReport: from(newer), LastAnswers: newer.Report.Scenarios}, archive: []string{"S1", "S2"}},
		"deleted, what oks answered stays": {task: Task{AnswersReport: from(newer), LastAnswers: []ScenarioResult{a("S1", "fail", ""), a("S2", "pass", "bot")}},
			now: []ScenarioResult{a("S2", "fail", "bot"), a("S4", "pass", "bot")}, archive: []string{"S1"}},
		"not kept, stored long ago":      {task: Task{LastAnswers: newer.Report.Scenarios, Verdicts: []ScenarioVerdict{judged("S1", 6)}}, now: []ScenarioResult{a("S1", "pass", "bot"), a("S2", "pass", "")}, report: newer, comments: []*Comment{newer}},
		"not kept, a newer report":       {task: Task{LastAnswers: older.Report.Scenarios, Verdicts: []ScenarioVerdict{judged("S9", 5)}}, report: newer, comments: []*Comment{older, newer}, archive: []string{"S1", "S3", "S2", "S9"}},
		"not kept, it repeats the old":   {task: Task{LastAnswers: older.Report.Scenarios[:1], Verdicts: []ScenarioVerdict{judged("S1", 4)}}, report: same, comments: []*Comment{older, same}, archive: []string{"S1"}},
		"not kept, the report is gone":   {task: Task{LastAnswers: newer.Report.Scenarios, Verdicts: []ScenarioVerdict{judged("S9", 6)}}, archive: []string{"S1", "S2"}},
		"nothing was and nothing is now": {},
	} {
		t.Run(name, func(t *testing.T) {
			step := c.task.StepTo(c.now, c.report, c.comments)
			assert.Equal(t, c.all, step.ArchiveAll)
			assert.ElementsMatch(t, c.archive, step.Archive)
			if c.report == nil {
				assert.True(t, step.Report.ID.IsZero())
				return
			}
			assert.Equal(t, *from(c.report), step.Report)
		})
	}
}

func TestAnswersFrom(t *testing.T) {
	shown := []ScenarioResult{{ID: "S1", Result: "pass"}}
	latest := func(result string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentReport, CreatedAt: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC), Report: &Report{Scenarios: []ScenarioResult{{ID: "S1", Result: result}}}}
	}
	same, other := latest("pass"), latest("fail")
	old := &Task{LastAnswers: shown}
	assert.Equal(t, AnswersReport{ID: same.ID, At: same.CreatedAt}, old.AnswersFrom(same))
	for name, c := range map[string]*Comment{"it says something else": other, "there is none": nil} {
		of := old.AnswersFrom(c)
		assert.False(t, of.ID.IsZero(), name)
		assert.NotEqual(t, other.ID, of.ID, name)
		known := &Task{LastAnswers: shown, AnswersReport: &of}
		assert.True(t, known.StepTo(other.Report.Scenarios, other, []*Comment{other}).ArchiveAll, name)
	}
}
