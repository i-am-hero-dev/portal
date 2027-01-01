package service

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Something else is stored and written between a report and the write of its answers. The
// task ends with what its comments say, whoever writes last.
func TestCreateReport_AnotherWriterComesBetween(t *testing.T) {
	x, y, at := strings.Repeat("a", 40), strings.Repeat("b", 40), time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	answer := func(result string) []model.ScenarioResult { return []model.ScenarioResult{{ID: "S1", Result: result}} }
	review := func(result string) *model.Comment {
		return &model.Comment{Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, SHA: x, Answers: answer(result)}}
	}
	report := func(sha string, answers []model.ScenarioResult) *model.Report {
		return &model.Report{Summary: "s", Commits: []model.CommitRef{{SHA: sha}}, Scenarios: answers}
	}
	all := []string{"all"}
	for name, c := range map[string]struct {
		before  []*model.Comment
		report  *model.Report
		between *model.Comment // stored after the report
		want    string
		judged  []string
	}{
		"nothing":                         {report: report(x, answer("pass")), want: "pass", judged: all},
		"a review that fails it":          {report: report(x, answer("pass")), between: review("fail"), want: "fail", judged: all},
		"a review that passes it":         {report: report(x, answer("fail")), between: review("pass"), want: "pass", judged: all},
		"a newer report":                  {report: report(x, answer("pass")), between: &model.Comment{Type: model.CommentReport, Report: report(y, answer("fail"))}, want: "fail", judged: all},
		"nothing, it repeats the answers": {before: []*model.Comment{{Type: model.CommentReport, Report: report(x, answer("pass"))}}, report: report(x, answer("pass")), want: "pass", judged: all},
		"newer work without answers":      {before: []*model.Comment{{Type: model.CommentReport, Report: report(x, answer("fail"))}}, report: report(y, nil), between: review("pass"), want: "fail"},
	} {
		for _, late := range []string{"before the read", "before the write"} {
			t.Run(name+" "+late, func(t *testing.T) {
				taskOID, minute := bson.NewObjectID(), 0
				var list []*model.Comment
				store := func(c *model.Comment) {
					minute++
					c.ID, c.TaskID, c.CreatedAt = bson.NewObjectID(), taskOID, at.Add(time.Duration(minute)*time.Minute)
					list = append(list, c)
				}
				ts := &answersMock{}
				ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
					return &model.Task{ID: taskOID, AnswersRev: ts.rev, LastAnswers: slices.Clone(ts.answers), AnswersReport: ts.report,
						Scenarios: []model.Scenario{{ID: "S1"}, {ID: "S2"}}, Verdicts: []model.ScenarioVerdict{{ID: "S1"}, {ID: "S9"}}}, nil
				}
				var svc *CommentServiceImpl
				other := func() {
					if c.between == nil {
						return
					}
					store(c.between)
					if c.between.Report != nil {
						svc.keepReportAnswers(commentTestCtx(), c.between)
						return
					}
					_, err := svc.KeepReviewAnswers(commentTestCtx(), taskOID, c.between.ID, x)
					require.NoError(t, err)
				}
				cs := &mockCommentStorage{
					createFn: func(_ context.Context, c *model.Comment) error {
						store(c)
						if late == "before the read" {
							other()
						} else {
							ts.between = other
						}
						return nil
					},
					findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return slices.Clone(list), nil },
					findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Comment, error) {
						return list[slices.IndexFunc(list, func(c *model.Comment) bool { return c.ID == id })], nil
					},
				}
				svc, _ = newCommentTestService(t, cs, ts)
				for _, b := range c.before {
					was := *b
					store(&was)
					ts.answers, ts.report = was.Report.Scenarios, &model.AnswersReport{ID: was.ID, At: was.CreatedAt}
				}
				_, err := svc.CreateReport(commentTestCtx(), taskOID.Hex(), c.report)
				require.NoError(t, err)
				if f := ts.between; f != nil { // the report had nothing to write
					ts.between = nil
					f()
				}
				require.Equal(t, answer(c.want), ts.answers)
				require.Equal(t, c.judged, ts.judged, "the verdicts of the owner that go to the history")
			})
		}
	}
}

// A report without answers got its time before an ok, and is stored after the answers of
// that ok were written. It names newer work, so it takes them off again.
func TestCreateReport_StoredLateWithoutAnswers(t *testing.T) {
	x, y, at := strings.Repeat("a", 40), strings.Repeat("b", 40), time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	taskOID := bson.NewObjectID()
	answer := func(result string) []model.ScenarioResult { return []model.ScenarioResult{{ID: "S1", Result: result}} }
	list := []*model.Comment{{ID: bson.NewObjectID(), TaskID: taskOID, CreatedAt: at, Type: model.CommentReport,
		Report: &model.Report{Commits: []model.CommitRef{{SHA: x}}, Scenarios: answer("fail")}}}
	ok := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, CreatedAt: at.Add(2 * time.Minute), Type: model.CommentReview,
		Review: &model.Review{Verdict: model.ReviewOK, SHA: x, Answers: answer("pass")}}
	ts := &answersMock{answers: answer("fail"), report: &model.AnswersReport{ID: list[0].ID, At: at}}
	ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		return &model.Task{ID: taskOID, AnswersRev: ts.rev, LastAnswers: slices.Clone(ts.answers), AnswersReport: ts.report}, nil
	}
	var svc *CommentServiceImpl
	cs := &mockCommentStorage{
		createFn: func(_ context.Context, c *model.Comment) error {
			list = append(list, ok)
			kept, err := svc.KeepReviewAnswers(commentTestCtx(), taskOID, ok.ID, x)
			require.NoError(t, err)
			require.True(t, kept)
			require.Equal(t, "pass", ts.answers[0].Result)
			c.ID, c.CreatedAt = bson.NewObjectID(), at.Add(time.Minute)
			list = []*model.Comment{list[0], c, ok}
			return nil
		},
		findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return slices.Clone(list), nil },
		findByIDFn:   func(context.Context, bson.ObjectID) (*model.Comment, error) { return ok, nil },
	}
	svc, _ = newCommentTestService(t, cs, ts)
	_, err := svc.CreateReport(commentTestCtx(), taskOID.Hex(), &model.Report{Summary: "s", Commits: []model.CommitRef{{SHA: y}}})
	require.NoError(t, err)
	require.Equal(t, answer("fail"), ts.answers)
	require.Empty(t, ts.judged)
}
