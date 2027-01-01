package model

import (
	"cmp"
	"slices"
)

// SettledDecisions are the decisions of a task that two models agreed on, the
// oldest first: the comments of each, the last of which agrees. comments are those
// of one task, the oldest first. A decision counts whether or not a question
// records it; one that the owner answered is not among them.
func SettledDecisions(comments []*Comment, questions []Question, prompts Prompts) [][]*Comment {
	_, settled := walkDecisions(comments, questions, prompts)
	questions = prompts.Agreed(comments, questions)
	for i := range questions {
		if questions[i].AnsweredWith != AnswerAgreed {
			continue
		}
		var said []*Comment
		for _, c := range comments {
			if c.DeletedAt == nil && c.MergedFrom == "" && cited(questions[i:i+1], c.ID.Hex()) {
				said = append(said, c)
			}
		}
		if len(said) > 1 && said[len(said)-1].Agrees() {
			settled = append(settled, said)
		}
	}
	last := func(d []*Comment) *Comment { return d[len(d)-1] }
	slices.SortStableFunc(settled, func(a, b []*Comment) int {
		return cmp.Or(last(a).CreatedAt.Compare(last(b).CreatedAt), cmp.Compare(last(a).ID.Hex(), last(b).ID.Hex()))
	})
	return settled
}
