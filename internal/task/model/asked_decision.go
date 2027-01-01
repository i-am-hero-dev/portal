package model

import (
	"maps"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Prompts says, by the id of a decision comment that a hold named, which model put the hold,
// "" for a person. A prompt of iamhero is neither model's, so only that tells whose word is
// missing.
type Prompts map[string]string

// Prompts are those of the newest hold on each comment.
func (t *Task) Prompts() Prompts {
	id, ok := t.HeldBy.DecisionComment()
	if !ok {
		return t.PromptHolds
	}
	p := Prompts{}
	maps.Copy(p, t.PromptHolds)
	p[id.Hex()] = t.HeldBy.By
	return p
}

// SetHeldBy puts, replaces or (nil) takes off the hold by hand. Whose word the old and the
// new one wait for stays known.
func (t *Task) SetHeldBy(r *HeldReason) {
	t.PromptHolds = t.Prompts() // of a hold from before PromptHolds too
	t.HeldBy = r
	t.PromptHolds = t.Prompts()
}

// side is the model that waits when the comment is not answered. A prompt that nobody held
// counts as Claude's: Codex is asked.
func (p Prompts) side(c *Comment) string {
	if c.AuthorID == ReviewLimitAuthor {
		if by, held := p[c.ID.Hex()]; held {
			return by
		}
	}
	return CommentModel(c)
}

// AskedDecision is the decision of the task that a model has to answer, and that model; nil
// when there is none. It is the open one (OpenDecision), but what the hold of the task waits
// for comes first when only the other model can end that. comments are the oldest first.
func (t *Task) AskedDecision(comments []*Comment) (asked *Comment, waits string) {
	p := t.Prompts()
	if asked = OpenDecision(comments, t.Questions, p); asked != nil {
		waits = otherModel(p.side(asked))
	}
	id, ok := t.HeldBy.DecisionComment()
	if !ok || !t.CanBeHeld() || cited(p.recorded(comments, t.Questions), id.Hex()) || !DecisionWaits(comments, t.Questions, id.Hex(), t.HeldBy.By) {
		return asked, waits
	}
	held := commentOf(comments, id)
	by := t.HeldBy.By
	if held.AuthorID != ReviewLimitAuthor {
		by = CommentModel(held)
	}
	if other := otherModel(by); asked == nil || by != "" && other != waits {
		return held, other
	}
	return asked, waits
}

// AnswerOf is the model that has to answer the decision comment c of the task.
func (t *Task) AnswerOf(c *Comment) string { return otherModel(t.Prompts().side(c)) }

// PromptAnswered reports whether the comment with this id is a prompt that has its answer.
// Another hold would turn its sides and ask for it anew.
func (t *Task) PromptAnswered(comments []*Comment, id bson.ObjectID) bool {
	c := commentOf(comments, id)
	return c != nil && c.AuthorID == ReviewLimitAuthor && !DecisionWaits(comments, t.Questions, id.Hex(), t.Prompts().side(c))
}

// otherModel is Codex for "": either may answer, and one has to be asked.
func otherModel(model string) string {
	if model == ModelCodex {
		return ModelClaude
	}
	return ModelCodex
}

func commentOf(comments []*Comment, id bson.ObjectID) *Comment {
	for _, c := range comments {
		if c.ID == id {
			return c
		}
	}
	return nil
}
