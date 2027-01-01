package model

import (
	"slices"
	"strings"
)

// precedes reports whether c may be from before the prompt of iamhero, and so is no word on
// it. Of one millisecond nobody can tell which came first: then it is none either, and the
// prompt waits on.
func (c *Comment) precedes(prompt *Comment) bool {
	return prompt != nil && prompt.AuthorID == ReviewLimitAuthor && !c.CreatedAt.After(prompt.CreatedAt)
}

// answered are the models that wrote one of the comments after the prompt. An
// earlier comment, such as a review, one of another task that was merged into this one, and
// the prompts of iamhero are no word on it.
func answered(prompt *Comment, said []*Comment) map[string]bool {
	out := map[string]bool{}
	for _, c := range said {
		if c.AuthorID != ReviewLimitAuthor && c.DeletedAt == nil && c.MergedFrom == "" && !c.precedes(prompt) {
			out[CommentModel(c)] = true
		}
	}
	return out
}

// about returns the prompts that an agreement is about: those among its comments, and
// those that a decision among them only names by the id. all are the comments of the task.
func (p Prompts) about(said, all []*Comment) (cited, named []*Comment) {
	for _, c := range all {
		id := c.ID.Hex()
		if c.AuthorID != ReviewLimitAuthor || c.Type != CommentDecision {
			continue
		}
		switch {
		case slices.ContainsFunc(said, func(o *Comment) bool { return o.ID == c.ID }):
			cited = append(cited, c)
		case namesAny(said, id):
			named = append(named, c)
		}
	}
	return cited, named
}

func namesAny(said []*Comment, id string) bool {
	return slices.ContainsFunc(said, func(c *Comment) bool {
		return c.Type == CommentDecision && c.MergedFrom == "" && strings.Contains(c.Body, id)
	})
}

// OneModel reports whether an agreement on a prompt lacks the word of a model. Of a
// prompt among its comments that is the model that did not hold, or both when a person did.
// One that the comments only name needs both, and one that nobody held any word. said are
// its comments that are still there: the word of a deleted one is gone, and says nothing.
// all are the comments of the task.
func (p Prompts) OneModel(said, all []*Comment) bool {
	cited, named := p.about(said, all)
	lacks := func(c *Comment, direct bool) bool {
		spoke := answered(c, said)
		by, held := p[c.ID.Hex()]
		switch {
		case !held:
			return len(spoke) == 0
		case direct && by != "":
			return !spoke[otherModel(by)]
		}
		return !spoke[ModelClaude] || !spoke[ModelCodex]
	}
	return slices.ContainsFunc(cited, func(c *Comment) bool { return lacks(c, true) }) ||
		slices.ContainsFunc(named, func(c *Comment) bool { return lacks(c, false) })
}

// unanswered reports whether an agreement is about a prompt and lacks the word that ends
// the hold: of the model that did not hold, or of any model when a person or nobody did.
func (p Prompts) unanswered(said, all []*Comment) bool {
	cited, named := p.about(said, all)
	return slices.ContainsFunc(append(cited, named...), func(c *Comment) bool {
		spoke, by := answered(c, said), p[c.ID.Hex()]
		return len(spoke) == 0 || by != "" && !spoke[otherModel(by)]
	})
}

// recorded are the questions without those that record an agreement on a prompt which lacks
// the word it waits for (unanswered): the prompt still waits for the other model. One that has a decision
// about a prompt among its positions, a comment that names its id, has the prompt too.
func (p Prompts) recorded(comments []*Comment, questions []Question) []Question {
	out := p.without(comments, questions, p.unanswered)
	for _, prompt := range comments {
		if prompt.AuthorID != ReviewLimitAuthor || prompt.Type != CommentDecision {
			continue
		}
		id := prompt.ID.Hex()
		for i := range out {
			if !cited(out[i:i+1], id) && namesAny(positionsOf(&out[i], comments), id) {
				out[i].Positions = append(slices.Clone(out[i].Positions), Position{CommentID: id})
			}
		}
	}
	return out
}

// Agreed are the questions without those whose agreement is of one model (OneModel).
func (p Prompts) Agreed(comments []*Comment, questions []Question) []Question {
	return p.without(comments, questions, p.OneModel)
}

// without returns a copy: the questions of the task stay as they are.
func (p Prompts) without(comments []*Comment, questions []Question, drop func(said, all []*Comment) bool) []Question {
	return slices.DeleteFunc(slices.Clone(questions), func(q Question) bool { //nolint:gocritic // a few
		return q.AnsweredWith == AnswerAgreed && drop(positionsOf(&q, comments), comments)
	})
}

// positionsOf are the comments that the question has among its positions.
func positionsOf(q *Question, comments []*Comment) []*Comment {
	var said []*Comment
	for _, c := range comments {
		if slices.ContainsFunc(q.Positions, func(p Position) bool { return p.CommentID == c.ID.Hex() }) {
			said = append(said, c)
		}
	}
	return said
}
