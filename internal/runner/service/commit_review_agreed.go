package service

import (
	"cmp"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// agreedDecisions are the decisions that two models settled on the task, all of
// them and whole: which one applies is the reviewer's to judge, and get_task does
// not return an old comment of a long history.
func agreedDecisions(comments []*taskmodel.Comment, t *taskmodel.Task) []model.AgreedDecision {
	settled := taskmodel.SettledDecisions(comments, t.Questions, t.Prompts())
	if len(settled) == 0 {
		return nil
	}
	out := make([]model.AgreedDecision, 0, len(settled))
	for _, d := range settled {
		a := model.AgreedDecision{Comments: make([]model.DecisionComment, 0, len(d))}
		for _, c := range d {
			a.Comments = append(a.Comments, model.DecisionComment{
				ID: c.ID.Hex(), By: cmp.Or(c.AuthorName, "an agent"), Model: taskmodel.CommentModel(c), At: c.CreatedAt, Text: c.Body,
			})
		}
		out = append(out, a)
	}
	return out
}
