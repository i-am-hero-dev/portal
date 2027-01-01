package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestLimitedBacks(t *testing.T) {
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes-60) * time.Minute) }
	said := func(minute int, verdict, sha string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentReview, AuthorID: "t#codex-1", CreatedAt: at(minute), Review: &Review{Verdict: verdict, SHA: sha}}
	}
	decision := func(minute int, author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorID: author, AuthorType: "agent", CreatedAt: at(minute), Body: body}
	}
	four := func() []*Comment {
		return []*Comment{said(1, ReviewBack, "aaaaaaa1"), said(2, ReviewBack, "aaaaaaa2"), said(3, ReviewBack, "aaaaaaa3"), said(4, ReviewBack, "aaaaaaa4")}
	}
	yesterday := four()
	yesterday[0].CreatedAt = now.Add(-19 * time.Hour)
	old := four()
	old[0].CreatedAt = now.Add(-25 * time.Hour)
	late := four()
	late[1].Review.Late = true
	const model, codex = "t#claude", "t#codex-2"
	ask, yes := decision(5, ReviewLimitAuthor, "Accept it?"), decision(6, codex, "Agree, accept it")
	person, elsewhere := decision(6, "alice", "accept it, see "+ask.ID.Hex()), decision(6, "alice", "the colour is blue")
	person.AuthorType, elsewhere.AuthorType = "user", "user"
	other, otherYes := decision(6, model, "A or B?"), decision(7, codex, "Agree")
	reworded := decision(6, model, "In place of "+ask.ID.Hex()+": only the nits move")
	answered := at(7)
	decided := func(with string, about ...*Comment) []Question {
		q := Question{Answer: "go on", AnsweredWith: with, AnsweredAt: &answered}
		for _, c := range about {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return []Question{q}
	}
	waits := decided(AnswerOwn, ask, yes)
	waits[0].Answer, waits[0].AnsweredWith, waits[0].AnsweredAt = "", "", nil

	limited := func(comments []*Comment, questions []Question) bool {
		backs, _ := (&Task{}).LimitedBacks(comments, questions, now)
		return backs != nil
	}
	for name, c := range map[string]struct {
		comments  []*Comment
		questions []Question
		limited   bool
	}{
		"three backs":                 {comments: four()[:3]},
		"four backs":                  {comments: four(), limited: true},
		"one of them before midnight": {comments: yesterday, limited: true},
		"one of them a day old":       {comments: old},
		"one of them late":            {comments: late},
		"two on one commit":           {comments: append(four()[:3], said(4, ReviewBack, "aaaaaaa3")), limited: true},
		"an ok since":                 {comments: append(four(), said(5, ReviewOK, "aaaaaaa5")), limited: true},
		"asked":                       {comments: append(four(), ask), limited: true},
		"agreed, not recorded yet":    {comments: append(four(), ask, yes), limited: true},
		"agreed and recorded":         {comments: append(four(), ask, yes), questions: decided(AnswerAgreed, ask, yes)},
		"another decision is settled": {comments: append(four(), ask, other, otherYes), questions: decided(AnswerAgreed, other, otherYes), limited: true},
		"settled in other words":      {comments: append(four(), ask, reworded, otherYes), questions: decided(AnswerAgreed, reworded, otherYes)},
		"a back after the decision":   {comments: append(four(), ask, yes, said(8, ReviewBack, "aaaaaaa5")), questions: decided(AnswerAgreed, ask, yes), limited: true},
		"a person decided":            {comments: append(four(), ask, person)},
		"a person decided another":    {comments: append(four(), ask, elsewhere), limited: true},
		"the owner answered":          {comments: append(four(), ask, yes), questions: decided(AnswerOwn, ask, yes)},
		"the owner answered another":  {comments: append(four(), ask), questions: decided(AnswerOwn, other, otherYes), limited: true},
		"the owner is asked":          {comments: append(four(), ask, yes), questions: waits, limited: true},
		"iamhero closed the question": {comments: append(four(), ask, yes), questions: decided(AnswerMoot, ask, yes), limited: true},
	} {
		assert.Equal(t, c.limited, limited(c.comments, c.questions), name)
	}
	backs, open := (&Task{}).LimitedBacks(append(four(), ask), nil, now)
	assert.Len(t, backs, 4)
	assert.Same(t, ask, open)
}
