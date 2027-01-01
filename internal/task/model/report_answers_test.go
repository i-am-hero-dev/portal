package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func answeredOK(minute int, report *model.Comment, result string) *model.Comment {
	c := verdictAt(minute, model.ReviewOK, "", report)
	c.Review.Answers = []model.ScenarioResult{{ID: "S1", Result: result}}
	return c
}

// The answers of a report ok stand while its report is the newest hand-over.
func TestAnswersOf_AReportOK(t *testing.T) {
	first := reportAt(0)
	first.Type, first.Report.Scenarios = model.CommentReport, []model.ScenarioResult{{ID: "S1", Result: "pass"}}
	failed := answeredOK(1, first, "fail")

	got, _ := model.AnswersOf([]*model.Comment{first, failed}, &model.WorkHistory{})
	assert.Equal(t, []model.ScenarioResult{{ID: "S1", Result: "fail"}}, got, "a fresh failure replaces the pass")

	second := reportAt(2)
	got, _ = model.AnswersOf([]*model.Comment{first, second, answeredOK(3, first, "fail")}, &model.WorkHistory{})
	assert.Equal(t, []model.ScenarioResult{{ID: "S1", Result: "pass"}}, got, "an ok of a replaced report answers nothing")
}

func TestUnreadReport(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	code, measured := reportAt(0, sha), reportAt(2)
	ok := verdictAt(1, model.ReviewOK, sha, nil)
	assert.Equal(t, measured, model.UnreadReport([]*model.Comment{code, ok, measured}), "the ok of the code is no verdict of the report")

	back := verdictAt(3, model.ReviewBack, "", measured)
	assert.Nil(t, model.UnreadReport([]*model.Comment{code, ok, measured, back}))
	corrected := reportAt(4)
	assert.Equal(t, corrected, model.UnreadReport([]*model.Comment{code, ok, measured, back, corrected}))
	assert.Nil(t, model.UnreadReport([]*model.Comment{code, measured}), "the code is read first")
}
