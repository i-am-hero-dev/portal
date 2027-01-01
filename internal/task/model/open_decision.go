package model

import (
	"regexp"
	"slices"

	"iamhero.dev/pkg/actor"
)

// The two models that settle a decision between them.
const (
	ModelClaude = "Claude"
	ModelCodex  = "Codex"
)

// CommentModel is the model that wrote a comment of an agent.
func CommentModel(c *Comment) string {
	if ByCodex(c.AuthorID, c.AuthorName) {
		return ModelCodex
	}
	return ModelClaude
}

// OpenDecision finds the decision that waits for the word of the other model: the
// newest comment of type decision that no comment of the other model followed.
// nil when there is none. comments are those of one task, the oldest first. A
// person's comment of that type settles it, and so does a question of the task that has it
// among its positions: both models spoke then, and the question is recorded with
// their answer or waits for the owner. Such a comment belongs to its own round:
// it neither waits for a word nor is one about another decision.
//
// "Agree" settles only a counterproposal that is still there to accept. Without one
// it is a proposal when it has a question ("Agree on a name: A or B?"), unless the same
// model has a decision open: then it agrees with itself, and that one goes on waiting.
// What iamhero asks by itself answers neither model, it is the next decision. prompts says
// whose word such a one waits for (Task.Prompts); when a person held on it, either word
// ends it.
func OpenDecision(comments []*Comment, questions []Question, prompts Prompts) *Comment {
	open, _ := walkDecisions(comments, questions, prompts)
	return open
}

// walkDecisions returns the open decision (OpenDecision), and the comments of each
// one that an answer settled without a question: the proposal, the counterproposal
// if there was one, and the comment that agrees.
func walkDecisions(comments []*Comment, questions []Question, prompts Prompts) (open *Comment, settled [][]*Comment) {
	questions = prompts.recorded(comments, questions)
	var asked, counter *Comment // counter: the answer to asked that did not accept it
	for _, c := range comments {
		if c.Type != CommentDecision || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		switch {
		case c.AuthorID != ReviewLimitAuthor && c.precedes(open):
		case c.AuthorType != string(actor.TypeAgent):
			open, counter = nil, nil
		case c.AuthorID == ReviewLimitAuthor:
			if !cited(questions, c.ID.Hex()) {
				open, counter = c, nil
			}
		case cited(questions, c.ID.Hex()):
			// What the same model said before it is replaced by it. What the other
			// model proposed is still open: this comment answered something else.
			if open != nil && prompts.side(open) == CommentModel(c) {
				open = nil
			}
			if counter != nil && CommentModel(counter) != CommentModel(c) {
				counter = nil // answered, and recorded
			}
		case open != nil && prompts.side(open) != CommentModel(c):
			switch {
			case !c.Agrees():
				asked, counter = open, c
			case prompts.side(open) != "": // else one model alone agreed with iamhero
				settled = append(settled, []*Comment{open, c})
			}
			open = nil
		case c.Agrees() && open != nil:
		case c.Agrees() && counter != nil && CommentModel(counter) != CommentModel(c):
			settled = append(settled, []*Comment{asked, counter, c})
			counter = nil
		case c.confirms(): // of a round that is over, or of a comment that is gone
		default:
			open, counter = c, nil
		}
	}
	return open, settled
}

// cited reports whether a question is about the comment: it is one of the
// positions that the two models took. That another question of the task was
// answered since says nothing about the comment.
func cited(questions []Question, commentID string) bool {
	return slices.ContainsFunc(questions, func(q Question) bool {
		return slices.ContainsFunc(q.Positions, func(p Position) bool { return p.CommentID == commentID })
	})
}

// agreement is how a comment that accepts the other one starts: the word alone,
// so "Agreement renewal: A or B?" is a proposal.
var agreement = regexp.MustCompile(`(?i)^[\s*_#]*agreed?([\s:.,;!*_—-]|$)`)

// Agrees reports whether the comment accepts what the other model proposed. A
// review does not, also with ok: it judges the work, not the decision.
func (c *Comment) Agrees() bool {
	return c.Type == CommentDecision && agreement.MatchString(c.Body)
}
