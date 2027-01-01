package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// The close rule reads the task as the answers of the ok left it: a new pass closes, a failure
// over an earlier pass does not. Answers that are not kept leave the task open unasked.
func TestReportReview_AnOKKeepsItsAnswers(t *testing.T) {
	for name, c := range map[string]struct{ before, passed, kept, closes bool }{
		"a new pass":            {passed: true, kept: true, closes: true},
		"a failure over a pass": {before: true, kept: true},
		"not kept":              {before: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			report := reportOnly(0)
			v.said = []*taskmodel.Comment{report}
			v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "@manual\nThe number is right"}}
			if c.before {
				v.work.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: "pass"}}
			}
			v.delivery(nil, delivery.Belongs{})
			id := v.reportHeld(report)
			rule := mocks.NewCloseRule(t)
			if c.kept {
				rule.EXPECT().MayCloseUnread(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, seen *taskmodel.Task) error {
					if len(seen.LastAnswers) == 1 && seen.LastAnswers[0].Result == "pass" {
						return nil
					}
					return errors.New("S1 has no pass")
				}).Once()
			}
			independent := v.opinion("")
			v.serve(func(s *mcpserver.Server) { s.WithCloseRule(rule); independent(s) })
			stored := v.stores()
			v.answeredReport(id)
			v.comments.ReviewAnswerKeeper.EXPECT().KeepReviewAnswers(mock.Anything, v.work.ID, mock.Anything, "").
				RunAndReturn(func(context.Context, bson.ObjectID, bson.ObjectID, string) (bool, error) {
					if c.kept {
						v.work.LastAnswers = stored.review.Answers
					}
					return c.kept, nil
				}).Once()
			if c.closes {
				v.tasks.Service.EXPECT().Update(mock.Anything, v.work.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
					return in.Status != nil && *in.Status == taskmodel.StatusDone
				})).Return(v.work, nil).Once()
			}

			args := v.verdict(id, "ok")
			args["scenario_answers"] = []map[string]any{{"id": "S1", "passed": c.passed, "evidence": "the log of 3 May says 7, the report says 9"}}
			out := v.must("review_task", args)
			assert.Equal(t, c.closes, strings.Contains(out, "closed: the report has its ok") && !strings.Contains(out, "not closed"), out)
		})
	}
}
