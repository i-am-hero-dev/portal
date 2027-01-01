package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

func TestSettledDecisions(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	say := func(author, body string) *Comment {
		at = at.Add(time.Minute)
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: at}
	}
	const claude, codex = "t#s1", "t#codex-1"
	person := say("alice", "Do B")
	person.AuthorType = string(actor.TypeUser)
	merged := say(codex, "Agree")
	merged.MergedFrom = "DEMO-9"
	recorded := func(with string, cs ...*Comment) []Question {
		q := Question{AnsweredWith: with}
		for _, c := range cs {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return []Question{q}
	}
	a, b, yes := say(claude, "A."), say(claude, "B."), say(codex, "Agree, A")
	no := say(codex, "Not A")
	for name, tc := range map[string]struct {
		comments  []*Comment
		questions []Question
		want      [][]string
	}{
		"nobody answered":           {[]*Comment{say(claude, "A.")}, nil, nil},
		"the other model agrees":    {[]*Comment{say(claude, "A."), say(codex, "Agree with A")}, nil, [][]string{{"A.", "Agree with A"}}},
		"the same model agrees":     {[]*Comment{say(claude, "A."), say("t#s2", "Agree")}, nil, nil},
		"the other one is against":  {[]*Comment{say(claude, "A."), say(codex, "B.")}, nil, nil},
		"the author takes theirs":   {[]*Comment{say(claude, "A."), say(codex, "B."), say(claude, "Agree, B")}, nil, [][]string{{"A.", "B.", "Agree, B"}}},
		"two, one after the other":  {[]*Comment{say(claude, "A."), say(codex, "Agree"), say(claude, "C."), say(codex, "Agreed")}, nil, [][]string{{"A.", "Agree"}, {"C.", "Agreed"}}},
		"a person decided":          {[]*Comment{say(claude, "A."), person, say(codex, "Agree")}, nil, nil},
		"on a task merged into it":  {[]*Comment{say(claude, "A."), merged}, nil, nil},
		"recorded in a question":    {[]*Comment{a, b, yes}, recorded(AnswerAgreed, a, yes), [][]string{{"A.", "Agree, A"}}},
		"the owner had to answer":   {[]*Comment{a, no}, recorded(AnswerOwn, a, no), nil},
		"its comments are gone":     {[]*Comment{yes}, recorded(AnswerAgreed, a, yes), nil},
		"asked and not answered":    {[]*Comment{a, no}, recorded("", a, no), nil},
		"a review is no agreement":  {[]*Comment{say(claude, "A."), {AuthorID: codex, Type: CommentReview, Body: "Agree"}}, nil, nil},
		"an agreement with nothing": {[]*Comment{say(codex, "Agree")}, nil, nil},
	} {
		var got [][]string
		for _, d := range SettledDecisions(tc.comments, tc.questions, nil) {
			var texts []string
			for _, c := range d {
				texts = append(texts, c.Body)
			}
			got = append(got, texts)
		}
		assert.Equal(t, tc.want, got, name)
	}
}

// A model that confirms its own word, or a prompt of iamhero, takes no part of a round away.
func TestSettledDecisions_WhatIsNoAnswer(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	const claude, codex = "t#s1", "t#codex-1"
	asked, counter, confirms, taken := say(claude, "A."), say(codex, "B"), say(codex, "Agreed with myself"), say(claude, "Agree, B")
	assert.Equal(t, [][]*Comment{{asked, counter, taken}}, SettledDecisions([]*Comment{asked, counter, confirms, taken}, nil, nil))

	own, prompt, accepts := say(codex, "A."), say(ReviewLimitAuthor, "Accept it?"), say(codex, "Agree, accept it")
	assert.Equal(t, [][]*Comment{{prompt, accepts}}, SettledDecisions([]*Comment{own, prompt, accepts}, nil, nil))
}
