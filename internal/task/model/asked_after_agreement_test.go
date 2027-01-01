package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// A question with positions counts only when it cites the "Agree", and iamhero's own prompt
// is no model that could be agreed with.
func TestAskedAfterAgreement(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	said := func(by, body string, ago time.Duration) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: by, AuthorName: by, Body: body, CreatedAt: at.Add(-ago)}
	}
	proposal, agree := said("claude#1", "A or B? A.", 2*time.Hour), said("codex-run-1", "Agree with A", time.Hour)
	still := said("claude#1", "Who may narrow it?", time.Minute)
	pair, task := []*Comment{proposal, agree, still}, &Task{}
	cites := func(cs ...*Comment) *Question {
		q := &Question{ID: "Q2", AskedAt: at}
		for _, c := range cs {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return q
	}
	assert.True(t, task.AskedAfterAgreement(pair, cites()))
	assert.True(t, task.AskedAfterAgreement(pair, cites(agree, still)))
	assert.False(t, task.AskedAfterAgreement(pair, cites(proposal, still)))
	prompt := said(ReviewLimitAuthor, "Four backs. Go on?", 2*time.Hour)
	assert.False(t, task.AskedAfterAgreement([]*Comment{prompt, agree}, cites()))
}
