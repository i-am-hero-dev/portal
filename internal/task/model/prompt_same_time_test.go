package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// MongoDB keeps milliseconds, and ids of two processes have no order. A comment of the
// millisecond of the prompt is no word on it, wherever the list has it; one of the next
// millisecond is.
func TestAskedDecision_ACommentOfTheMillisecondOfThePrompt(t *testing.T) {
	at, now := tick(), utc.Now()
	say := func(kind, author, body string, after time.Duration) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: kind, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: at.Add(after)}
	}
	prompt := say(CommentDecision, ReviewLimitAuthor, "Accept it?", 0)
	id := prompt.ID.Hex()
	for name, c := range map[string]struct {
		after time.Duration
		word  bool
	}{"before": {-time.Millisecond, false}, "the same": {0, false}, "after": {time.Millisecond, true}} {
		t.Run(name, func(t *testing.T) {
			review := say(CommentReview, "t#s1", "review: ok", c.after)
			codex := say(CommentDecision, "t#codex-1", "Agree on "+id, time.Minute)
			agreed := []Question{{ID: "Q1", Answer: "Yes", AnsweredAt: &now, AnsweredWith: AnswerAgreed, Positions: []Position{{CommentID: review.ID.Hex()}, {CommentID: codex.ID.Hex()}}}}
			said := []*Comment{review, codex}
			for _, all := range [][]*Comment{{review, prompt, codex}, {prompt, review, codex}} {
				person, held := Prompts{id: ""}, Prompts{id: ModelCodex}
				assert.Equal(t, !c.word, person.OneModel(said, all), "what ask_owner refuses")
				assert.Equal(t, c.word, limitSettled(all, person.Agreed(all, agreed), prompt), "the limit of the reviews")
				assert.Equal(t, !c.word, DecisionWaits(all, agreed, id, ModelCodex), "the hold of Codex")
				open := OpenDecision(all, agreed, held)
				assert.Equal(t, !c.word, open == prompt, "who is asked")
			}

			reply := say(CommentDecision, "t#s1", "Agree", c.after)
			all := []*Comment{prompt, reply}
			assert.Equal(t, !c.word, DecisionWaits(all, nil, id, ModelCodex), "a direct reply")
			assert.Equal(t, !c.word, OpenDecision(all, nil, Prompts{id: ModelCodex}) == prompt, "a direct reply")
		})
	}
}
