package model

import "slices"

// AskedAfterAgreement reports whether q was asked although two models had agreed, and still
// needs a round: no decision comment followed it, or the last one still waits for the other
// model. A question with positions counts only when it cites the "Agree" itself, else the two
// disagree. comments are in the order they were written.
func (t *Task) AskedAfterAgreement(comments []*Comment, q *Question) bool {
	after := slices.IndexFunc(comments, func(c *Comment) bool { return c.Type == CommentDecision && c.CreatedAt.After(q.AskedAt) })
	before := comments
	if after >= 0 {
		// a person's comment or an answer since then ends it, an unanswered comment does not
		if open, _ := walkDecisions(comments, nil, t.Prompts()); open == nil || !open.CreatedAt.After(q.AskedAt) {
			return false
		}
		before = comments[:after]
	}
	_, settled := walkDecisions(before, nil, t.Prompts())
	return slices.ContainsFunc(settled, func(pair []*Comment) bool {
		agreed := pair[len(pair)-1].ID.Hex()
		// an "Agree" with iamhero's own prompt is one model alone
		return pair[0].AuthorID != ReviewLimitAuthor && (len(q.Positions) == 0 || slices.ContainsFunc(q.Positions, func(p Position) bool { return p.CommentID == agreed }))
	})
}
