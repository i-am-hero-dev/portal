package mcpserver

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ReviewAnswerIO is what a reviewer found out about one @manual scenario.
type ReviewAnswerIO struct {
	ID       string `json:"id" jsonschema:"the scenario id, S1, S2…"`
	Passed   bool   `json:"passed" jsonschema:"true: what the scenario asks holds, you read it yourself"`
	Evidence string `json:"evidence" jsonschema:"what you read, where, and what it said, max 2000 characters; never just ok/done"`
}

// reviewAnswers checks the answers of a verdict against the scenarios of the task.
func reviewAnswers(ctx context.Context, t *taskmodel.Task, in []ReviewAnswerIO) ([]taskmodel.ScenarioResult, error) {
	if len(in) == 0 {
		return nil, nil
	}
	by := actor.FromContext(ctx, tenant.Get(ctx)).Name
	out := make([]taskmodel.ScenarioResult, 0, len(in))
	for _, a := range in {
		r := taskmodel.ScenarioResult{ID: strings.TrimSpace(a.ID), Result: "pass", EvidenceKind: "reasoning", Evidence: a.Evidence, By: by}
		if !a.Passed {
			r.Result, r.Note = "fail", a.Evidence
		}
		out = append(out, r)
	}
	if err := taskmodel.CheckReviewAnswers(out, t.Scenarios); err != nil {
		return nil, errx.Validation(err.Error() + ". Nothing was stored")
	}
	return out, nil
}

func reviewAnswerViews(rs []taskmodel.ScenarioResult) []ReviewAnswerIO {
	var out []ReviewAnswerIO
	for i := range rs {
		out = append(out, ReviewAnswerIO{ID: rs[i].ID, Passed: rs[i].Result == "pass", Evidence: rs[i].Evidence})
	}
	return out
}

// keepAnswers puts the answers of a verdict that counts on the task, where the rule for
// closing reads them. note tells the reviewer when that was not done.
func (s *Server) keepAnswers(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, commentID bson.ObjectID, sha string) (note string) {
	if len(r.Answers) == 0 {
		return ""
	}
	const saved = "; the scenario_answers are only in the review: "
	if !r.Accepts() {
		return saved + "an ok that counts puts them on the task"
	}
	ed, ok := s.cfg.Comments.(task.ReviewAnswerKeeper)
	if !ok || sha == "" && r.Report.IsZero() {
		return saved + "this review names no commit"
	}
	kept, err := ed.KeepReviewAnswers(context.WithoutCancel(ctx), t.ID, commentID, sha)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Error("keep the answers of a review", zap.String("task", t.Key), zap.Error(err))
		return saved + "storing them on the task failed, answer them with report_progress"
	}
	if !kept {
		return saved + "newer work or a newer report replaced them"
	}
	return ""
}
