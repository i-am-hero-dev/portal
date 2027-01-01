package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

func TestOpenDecision(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	say := func(author, body string) *Comment {
		at = at.Add(time.Minute)
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: at}
	}
	const claude, codex = "t#s1", "t#codex-1"
	person := say("alice", "Do B")
	person.AuthorType = string(actor.TypeUser)
	note := say(codex, "Agree")
	note.Type = CommentNote
	for name, tc := range map[string]struct {
		comments []*Comment
		want     string
	}{
		"nobody answered":                      {[]*Comment{say(claude, "A or B? A.")}, "A or B? A."},
		"a proposal about agreements":          {[]*Comment{say(claude, "Agreement renewal: A) renew B) cancel. I recommend A.")}, "Agreement renewal: A) renew B) cancel. I recommend A."},
		"the first one agrees with nobody":     {[]*Comment{say(claude, "Agree on a name: A or B? I recommend A.")}, "Agree on a name: A or B? I recommend A."},
		"a note is no answer":                  {[]*Comment{say(claude, "A."), note}, "A."},
		"the other model agrees":               {[]*Comment{say(claude, "A."), say(codex, "**Agree.** A is right")}, ""},
		"the other model is against":           {[]*Comment{say(claude, "A."), say(codex, "B, because")}, ""},
		"the author takes it":                  {[]*Comment{say(claude, "A."), say(codex, "B, because"), say(claude, "Agree, B")}, ""},
		"the author adds something":            {[]*Comment{say(claude, "A."), say(claude, "Or C.")}, "Or C."},
		"the next decision":                    {[]*Comment{say(claude, "A."), say(codex, "Agree"), say(codex, "And D?")}, "And D?"},
		"a proposal after an agreement":        {[]*Comment{say(claude, "A."), say(codex, "Agree"), say(claude, "Agree on a name?")}, "Agree on a name?"},
		"a counterproposal is taken once":      {[]*Comment{say(claude, "A."), say(codex, "B"), say(claude, "Agree, B"), say(claude, "Agree on a name?")}, "Agree on a name?"},
		"a person took the counter":            {[]*Comment{say(claude, "A."), say(codex, "B"), person, say(claude, "Agree on a name?")}, "Agree on a name?"},
		"the author insists, then agrees":      {[]*Comment{say(claude, "A."), say(codex, "B"), say(claude, "Still A"), say(codex, "Still B"), say(claude, "Agree, B")}, ""},
		"a person decides":                     {[]*Comment{say(claude, "A."), person}, ""},
		"the author confirms a finished round": {[]*Comment{say(claude, "A."), say(codex, "Agree"), say(claude, "Agreed, I do A")}, ""},
		"what it accepted is deleted":          {[]*Comment{say(codex, "Agree with A")}, ""},
		"the other one confirms its counter":   {[]*Comment{say(claude, "A."), say(codex, "B"), say(codex, "Agreed with myself"), say(claude, "Agree, B")}, ""},
		"iamhero asks after Codex":             {[]*Comment{say(codex, "A."), say(ReviewLimitAuthor, "Accept it?")}, "Accept it?"},
		"iamhero asks after Claude":            {[]*Comment{say(claude, "A."), say(ReviewLimitAuthor, "Accept it?")}, "Accept it?"},
		"iamhero asked and Codex answered":     {[]*Comment{say(codex, "A."), say(ReviewLimitAuthor, "Accept it?"), say(codex, "Agree, accept it")}, ""},
		"the same model agrees itself":         {[]*Comment{say(claude, "A."), say("t#s2", "Agree")}, "A."},
	} {
		t.Run(name, func(t *testing.T) {
			got := ""
			if c := OpenDecision(tc.comments, nil, nil); c != nil {
				got = c.Body
			}
			assert.Equal(t, tc.want, got)
		})
	}
	c, answered := say(claude, "A."), at.Add(time.Hour)
	other := Question{AnsweredAt: &answered, Positions: []Position{{CommentID: bson.NewObjectID().Hex()}}}
	assert.NotNil(t, OpenDecision([]*Comment{c}, []Question{{AnsweredAt: &answered}, other}, nil), "the owner answered something else")
	about := Question{Positions: []Position{{CommentID: c.ID.Hex()}, {CommentID: bson.NewObjectID().Hex()}}}
	assert.Nil(t, OpenDecision([]*Comment{c}, []Question{about}, nil), "it waits for the owner")
	about.AnsweredAt = &answered
	assert.Nil(t, OpenDecision([]*Comment{c}, []Question{other, about}, nil), "the owner answered it")
}

// A round that is recorded with its question takes no other proposal with it.
func TestOpenDecision_ARecordedRoundIsOver(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	about := func(cs ...*Comment) []Question {
		q := Question{Text: "A or B?", Answer: "A"}
		for _, c := range cs {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return []Question{q}
	}
	const claude, codex = "t#s1", "t#codex-1"
	review := &Comment{ID: bson.NewObjectID(), Type: CommentReview, AuthorType: string(actor.TypeAgent), AuthorID: claude, Review: &Review{Verdict: ReviewBack}}
	first, agree, fresh := say(claude, "A."), say(codex, "Agree"), say(claude, "Keep C?")

	assert.Equal(t, fresh, OpenDecision([]*Comment{review, agree, fresh}, about(review, agree), nil), "Codex agreed with a review, the new one waits for it")
	assert.Nil(t, OpenDecision([]*Comment{review, agree, fresh, say(codex, "Yes, C")}, about(review, agree), nil))
	assert.Nil(t, OpenDecision([]*Comment{review, agree}, about(review, agree), nil))
	assert.Equal(t, fresh, OpenDecision([]*Comment{first, agree, fresh}, about(first, agree), nil))
	name := say(claude, "Agree on a name: A or B? I recommend A.")
	assert.Equal(t, name, OpenDecision([]*Comment{review, agree, name}, about(review, agree), nil), "nothing is left to agree with")
	assert.Equal(t, name, OpenDecision([]*Comment{first, agree, name}, about(first, agree), nil))
	against, taken := say(codex, "B, because"), say(claude, "Agree, B")
	assert.Equal(t, name, OpenDecision([]*Comment{first, against, name}, about(first, against), nil), "a recorded counterproposal is over too")
	assert.Equal(t, name, OpenDecision([]*Comment{first, against, taken, name}, about(against, taken), nil))
	assert.Nil(t, OpenDecision([]*Comment{review, agree, first, against, taken}, about(review, agree), nil), "the author takes the counterproposal of a later round")
	assert.Equal(t, fresh, OpenDecision([]*Comment{first, fresh, agree}, about(first, agree), nil), "the answer was to the first")
	assert.Nil(t, OpenDecision([]*Comment{first, fresh, agree}, about(fresh, agree), nil), "the second replaced the first")
}

func TestComment_Agrees(t *testing.T) {
	for body, want := range map[string]bool{
		"Agree: keep them.": true, "**Agreed.** Keep them.": true, "\tagree": true, "Agree — keep them.": true,
		"Disagree: delete them.": false, "I would not agree.": false, "Delete them.": false, "": false,
		"Agreeable as it sounds, no.": false, "> Agree: keep them.\n\nNo, delete them.": false, "Agree?": false, "Agreement renewal: A or B?": false,
	} {
		assert.Equal(t, want, (&Comment{Type: CommentDecision, Body: body}).Agrees(), body)
	}
	assert.False(t, (&Comment{Type: CommentReview, Body: "Agree", Review: &Review{Verdict: ReviewOK}}).Agrees(),
		"an ok on the work is no answer to the decision")
}
