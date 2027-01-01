package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// A prompt of iamhero is of neither model: who holds on it says whose word is missing.
func TestDecisionWaits_APromptOfIamhero(t *testing.T) {
	say := func(author string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: "Accept it", CreatedAt: tick()}
	}
	prompt, claude, codex, person := say(ReviewLimitAuthor), say("t#s1"), say("t#codex-1"), say("alice")
	person.AuthorType = string(actor.TypeUser)
	for by, want := range map[string]struct{ afterClaude, afterCodex bool }{
		ModelClaude: {true, false},
		ModelCodex:  {false, true},
		"":          {false, false}, // a person put it, or it is from before By was stored
	} {
		id := prompt.ID.Hex()
		assert.True(t, DecisionWaits([]*Comment{prompt, say(ReviewLimitAuthor)}, nil, id, by), by)
		assert.Equal(t, want.afterClaude, DecisionWaits([]*Comment{prompt, claude}, nil, id, by), by)
		assert.Equal(t, want.afterCodex, DecisionWaits([]*Comment{prompt, codex}, nil, id, by), by)
		assert.False(t, DecisionWaits([]*Comment{prompt, person}, nil, id, by), by)
		assert.Equal(t, want.afterClaude, DecisionToHoldFor([]*Comment{prompt, claude}, nil, id, by) != nil, by)
	}
	assert.True(t, DecisionWaits([]*Comment{claude}, nil, claude.ID.Hex(), ModelCodex), "any other decision has its own author")
	assert.False(t, DecisionWaits([]*Comment{claude, codex}, nil, claude.ID.Hex(), ModelCodex))
}

func TestNewerThanQuestion(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	task := &Task{Questions: []Question{{ID: "Q1", AskedAt: at}, {ID: "Q12", AskedAt: at.Add(time.Hour)}}}
	for name, tc := range map[string]struct {
		said time.Time
		id   string
		want bool
	}{
		"before":          {at.Add(-time.Millisecond), "Q1", false},
		"at once":         {at, "Q1", false},
		"after":           {at.Add(time.Millisecond), "Q1", true},
		"another one":     {at.Add(time.Minute), "Q12", false},
		"no question":     {at, "", true},
		"a part of an id": {at.Add(time.Minute), "Q", true},
	} {
		assert.Equal(t, tc.want, task.NewerThanQuestion(&Comment{CreatedAt: tc.said}, tc.id), name)
	}
}
