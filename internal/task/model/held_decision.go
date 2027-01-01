package model

import (
	"cmp"
	"regexp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// DecisionWaits reports whether the comment with this id, a decision, still waits for the
// word of the other model. It does until a later decision of that model or of a person
// comes, or a question has the comment among its positions. What the same model adds
// answers nothing, unless a question records that instead, and neither does what iamhero
// asks by itself. A question in triage records nothing yet. The comment of a person, and
// one that is not among comments (deleted, or no decision) wait for nothing. Whether the
// comment proposed anything is for DecisionToHoldFor. comments are those of one task, the oldest first.
//
// by is the model that waits. It counts only for a prompt of iamhero, which is neither
// model's: the word of the other one than by answers it, of either one when by is "".
func DecisionWaits(comments []*Comment, questions []Question, id, by string) bool {
	questions = Prompts{id: by}.recorded(comments, questions)
	for i := range questions {
		if q := &questions[i]; cited(questions[i:i+1], id) {
			return q.Open() && q.InTriage()
		}
	}
	var asked *Comment
	for _, c := range comments {
		if c.Type != CommentDecision || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		switch {
		case c.ID.Hex() == id:
			if asked = c; c.AuthorType != string(actor.TypeAgent) {
				return false
			}
			if c.AuthorID != ReviewLimitAuthor {
				by = CommentModel(c)
			}
		case asked == nil, c.precedes(asked):
		case c.AuthorID == ReviewLimitAuthor:
		case c.AuthorType != string(actor.TypeAgent):
			return false
		case (CommentModel(c) == by) == cited(questions, c.ID.Hex()):
			return false // the word of the other model, or a newer proposal that is recorded
		}
	}
	return asked != nil
}

// DecisionToHoldFor is the decision with this id when a new hold may wait for its answer:
// it still waits for one (DecisionWaits), and it proposes something. nil otherwise. by is
// the model that puts the hold.
func DecisionToHoldFor(comments []*Comment, questions []Question, id, by string) *Comment {
	at := slices.IndexFunc(comments, func(c *Comment) bool { return c.ID.Hex() == id })
	if at < 0 || !DecisionWaits(comments, questions, id, by) {
		return nil
	}
	c := comments[at]
	if c.Agrees() && !slices.Contains(proposals(comments[:at+1], questions), c) {
		return nil
	}
	return c
}

// proposals are the decisions among comments that ask for an answer, the oldest first. One
// that starts with "Agree" asks when it has a question and no proposal of the other model
// waited then (DecisionWaits): "Agree on a name: A or B?" asks, "Agreed, I do A" confirms,
// also when it is the first one: what it accepted may be deleted. What iamhero asks by itself
// is neither model's proposal, so nobody accepts it.
func proposals(comments []*Comment, questions []Question) []*Comment {
	var asked []*Comment
	for i, c := range comments {
		if c.Type != CommentDecision || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		if c.AuthorID == ReviewLimitAuthor {
			continue
		}
		accepts := func(p *Comment) bool {
			return CommentModel(p) != CommentModel(c) && DecisionWaits(comments[:i], questions, p.ID.Hex(), "")
		}
		if !c.Agrees() || !c.confirms() && !slices.ContainsFunc(asked, accepts) {
			asked = append(asked, c)
		}
	}
	return asked
}

// question is a question mark that is not inside a word or address, in a line that quotes nobody.
var question = regexp.MustCompile(`(?m)^[ \t]*[^>\s].*\?([^\pL\pN=&/%]|$)`)

// confirms reports whether the comment only accepts: it asks nothing itself.
func (c *Comment) confirms() bool { return c.Agrees() && !question.MatchString(c.Body) }

// DecisionOf is the newest decision of a model that a hold may wait for
// (DecisionToHoldFor), nil when there is none. author "" is a person, who waits for
// either model. Nobody waits for the answer to a prompt of iamhero without naming it.
func DecisionOf(comments []*Comment, questions []Question, author string) *Comment {
	for _, c := range slices.Backward(comments) {
		if c.AuthorID == ReviewLimitAuthor || author != "" && author != CommentModel(c) {
			continue
		}
		if d := DecisionToHoldFor(comments, questions, c.ID.Hex(), author); d != nil {
			return d
		}
	}
	return nil
}

// DecisionComment is the comment that a hold for a decision waits for, false when it
// waits for a question or is another kind of hold.
func (r *HeldReason) DecisionComment() (bson.ObjectID, bool) {
	if r == nil || r.Kind != HeldDecision {
		return bson.NilObjectID, false
	}
	id, err := bson.ObjectIDFromHex(r.Ref)
	return id, err == nil
}

// QuestionOpen reports whether the question with this id has no answer yet.
func (t *Task) QuestionOpen(id string) bool {
	for i := range t.Questions {
		if q := &t.Questions[i]; q.ID == id {
			return q.Open() && !q.IsSplitProposal()
		}
	}
	return false
}

// NewestOpenQuestion is the id of the question that was asked last of those without an
// answer, "" when there is none.
func (t *Task) NewestOpenQuestion() string {
	for i := len(t.Questions) - 1; i >= 0; i-- {
		if id := t.Questions[i].ID; t.QuestionOpen(id) {
			return id
		}
	}
	return ""
}

// NewerThanQuestion reports whether the comment came after the question with this id was
// asked. Of the same moment it did not: the owner surely answers.
func (t *Task) NewerThanQuestion(c *Comment, id string) bool {
	for i := range t.Questions {
		if q := &t.Questions[i]; q.ID == id {
			return c.CreatedAt.After(q.AskedAt)
		}
	}
	return true
}

// decisionWords is the reason of a hold for a decision after "waits for".
func (r *HeldReason) decisionWords() string {
	what := r.Ref
	if id, ok := r.DecisionComment(); ok {
		what = "the decision " + id.Hex()[:8]
	}
	if r.Text == "" {
		return "the answer to " + cmp.Or(what, "a decision")
	}
	return r.Text + ", until " + what + " is answered"
}
