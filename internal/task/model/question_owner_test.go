package model

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/utc"
)

func TestOwnersStep(t *testing.T) {
	now := utc.Now()
	hands := Question{ID: "Q1", OwnerHands: "make release"}
	answered, returned, plain := hands, hands, hands
	answered.AnsweredAt = &now
	returned.Triage = &QuestionTriage{State: TriageReturned}
	plain.OwnerHands = ""
	for name, c := range map[string]struct {
		status, from string
		q            Question
		want         bool
	}{
		"in review":                  {StatusReview, "", hands, true},
		"on hold from review":        {StatusHold, StatusReview, hands, true},
		"sent back":                  {StatusInProgress, "", hands, false},
		"on hold from work":          {StatusHold, StatusInProgress, hands, false},
		"answered":                   {StatusReview, "", answered, false},
		"returned by the triage":     {StatusReview, "", returned, false},
		"a question of another kind": {StatusReview, "", plain, false},
	} {
		task := &Task{Status: c.status, HeldFrom: c.from, Questions: []Question{c.q}}
		assert.Equal(t, c.want, task.OwnersStep() != nil, name)
	}
}
