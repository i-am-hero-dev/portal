package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

func TestDecisionWaits(t *testing.T) {
	say := func(author string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: "A or B?", CreatedAt: tick()}
	}
	const claude, codex = "t#s1", "t#codex-1"
	person, note, merged := say("alice"), say(codex), say(codex)
	person.AuthorType, note.Type, merged.MergedFrom = string(actor.TypeUser), CommentNote, "DEMO-2"
	limit := say(ReviewLimitAuthor)
	before, asked, again, answer := say(codex), say(claude), say(claude), say(codex)
	about := func(cs ...*Comment) []Question {
		q := Question{ID: "Q1"}
		for _, c := range cs {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return []Question{q}
	}
	triaged := about(asked)
	triaged[0].Triage = &QuestionTriage{State: TriagePending}
	for name, tc := range map[string]struct {
		comments  []*Comment
		questions []Question
		want      bool
	}{
		"nobody answered":                           {[]*Comment{asked}, nil, true},
		"what came before is no answer":             {[]*Comment{before, asked}, nil, true},
		"the other model answered":                  {[]*Comment{asked, answer}, nil, false},
		"a person answered":                         {[]*Comment{asked, person}, nil, false},
		"the same model adds something":             {[]*Comment{asked, again}, nil, true},
		"and then the other one answers":            {[]*Comment{asked, again, answer}, nil, false},
		"a note is no answer":                       {[]*Comment{asked, note}, nil, true},
		"one of a merged task is no answer":         {[]*Comment{asked, merged}, nil, true},
		"a question has it":                         {[]*Comment{asked}, about(asked), false},
		"the other model answered another question": {[]*Comment{asked, answer}, about(answer), true},
		"a question has the newer proposal":         {[]*Comment{asked, again}, about(again), false},
		"the question that has it is in triage":     {[]*Comment{asked}, triaged, true},
		"iamhero asks something by itself":          {[]*Comment{asked, limit}, nil, true},
		"it is gone":                                {[]*Comment{answer}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, DecisionWaits(tc.comments, tc.questions, asked.ID.Hex(), ""))
		})
	}
}

func TestDecisionToHoldFor_NobodyWillAnswerThese(t *testing.T) {
	at := func(author string, of actor.Type, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(of), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	asked := at("t#s1", actor.TypeAgent, "A or B?")
	agrees, person := at("t#codex-1", actor.TypeAgent, "Agree with A."), at("alice", actor.TypeUser, "Do B")
	assert.Nil(t, DecisionToHoldFor([]*Comment{asked, agrees}, nil, agrees.ID.Hex(), ""))
	assert.Nil(t, DecisionToHoldFor([]*Comment{asked, person}, nil, person.ID.Hex(), ""))
	assert.Nil(t, DecisionToHoldFor([]*Comment{asked, agrees}, nil, asked.ID.Hex(), ""), "answered")
	assert.Nil(t, DecisionToHoldFor([]*Comment{asked}, nil, agrees.ID.Hex(), ""), "not on the task")
	assert.Same(t, asked, DecisionToHoldFor([]*Comment{asked}, nil, asked.ID.Hex(), ""))
}

func TestDecisionOf(t *testing.T) {
	const claude, codex = "t#s1", "t#codex-1"
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	a1, a2, b1, b2 := say(claude, "A or B?"), say(claude, "C or D?"), say(codex, "No, B."), say(codex, "D or E?")
	limit, aAgrees, bAgrees := say(ReviewLimitAuthor, "Accept it?"), say(claude, "Agree, accept it"), say(codex, "Agree, accept it")
	bNames := say(codex, "Agree on a name: A or B?")
	names, again := say(claude, "Agree on a name: A or B?"), say(claude, "Agreed, I do B")
	person := say("alice", "Do B")
	person.AuthorType = string(actor.TypeUser)
	about := func(cs ...*Comment) []Question {
		q := Question{ID: "Q1"}
		for _, c := range cs {
			q.Positions = append(q.Positions, Position{CommentID: c.ID.Hex()})
		}
		return []Question{q}
	}
	for name, tc := range map[string]struct {
		comments  []*Comment
		questions []Question
		author    string
		want      *Comment
	}{
		"its own proposal":                                 {[]*Comment{a1}, nil, ModelClaude, a1},
		"the newest of its own":                            {[]*Comment{a1, a2}, nil, ModelClaude, a2},
		"the other one owes the answer":                    {[]*Comment{a1}, nil, ModelCodex, nil},
		"its counterproposal":                              {[]*Comment{a1, b1}, nil, ModelCodex, b1},
		"answered by a counterproposal":                    {[]*Comment{a1, b1}, nil, ModelClaude, nil},
		"a person waits for either":                        {[]*Comment{a1, b1}, nil, "", b1},
		"a person decided":                                 {[]*Comment{a1, person}, nil, ModelClaude, nil},
		"iamhero asked after Codex":                        {[]*Comment{b1, limit}, nil, ModelCodex, b1},
		"iamhero asked after Claude":                       {[]*Comment{a1, limit}, nil, ModelClaude, a1},
		"only iamhero asked, Claude":                       {[]*Comment{limit}, nil, ModelClaude, nil},
		"only iamhero asked, a person":                     {[]*Comment{limit}, nil, "", nil},
		"Claude agrees with iamhero":                       {[]*Comment{limit, aAgrees}, nil, ModelClaude, nil},
		"Codex agrees with iamhero":                        {[]*Comment{limit, bAgrees}, nil, ModelCodex, nil},
		"Claude agrees with Codex after a prompt":          {[]*Comment{b1, limit, aAgrees}, nil, ModelClaude, nil},
		"Codex agrees with Claude after a prompt":          {[]*Comment{a1, limit, bAgrees}, nil, ModelCodex, nil},
		"Claude confirms what Codex agreed to":             {[]*Comment{a1, bAgrees, aAgrees}, nil, ModelClaude, nil},
		"Claude confirms what a person decided":            {[]*Comment{a1, person, aAgrees}, nil, ModelClaude, nil},
		"Claude agrees with itself":                        {[]*Comment{a1, aAgrees}, nil, ModelClaude, a1},
		"what it accepted is deleted":                      {[]*Comment{aAgrees}, nil, ModelClaude, nil},
		"it gave up its counterproposal, recorded":         {[]*Comment{b1, a1, aAgrees}, about(b1, aAgrees), ModelClaude, nil},
		"a proposal that starts with Agree":                {[]*Comment{names}, nil, ModelClaude, names},
		"a proposal after an agreement":                    {[]*Comment{a1, bAgrees, names}, nil, ModelClaude, names},
		"a proposal after a counterproposal was taken":     {[]*Comment{a1, b1, aAgrees, names}, nil, ModelClaude, names},
		"a proposal after a person decided":                {[]*Comment{a1, b1, person, names}, nil, ModelClaude, names},
		"a proposal after a recorded round":                {[]*Comment{a1, b1, names}, about(a1, b1), ModelClaude, names},
		"a proposal after a recorded acceptance":           {[]*Comment{a1, b1, aAgrees, names}, about(b1, aAgrees), ModelClaude, names},
		"a proposal after a prompt":                        {[]*Comment{limit, names}, nil, ModelClaude, names},
		"a proposal after an answered prompt":              {[]*Comment{limit, bAgrees, names}, nil, ModelClaude, names},
		"a proposal that is answered":                      {[]*Comment{a1, bAgrees, names, b1}, nil, ModelClaude, nil},
		"the author confirms after its new proposal":       {[]*Comment{a1, bAgrees, names, aAgrees}, nil, ModelClaude, names},
		"it accepts the counterproposal with a question":   {[]*Comment{a1, b1, names}, nil, ModelClaude, nil},
		"it accepts the proposal with a question":          {[]*Comment{b1, names}, nil, ModelClaude, nil},
		"a new proposal beside its open one":               {[]*Comment{a1, names}, nil, ModelClaude, names},
		"beside its open one, the other answered both":     {[]*Comment{a1, names, b1}, nil, ModelClaude, nil},
		"a proposal after a confirmation":                  {[]*Comment{a1, bAgrees, aAgrees, names}, nil, ModelClaude, names},
		"a proposal after the other one confirmed":         {[]*Comment{a1, person, bAgrees, names}, nil, ModelClaude, names},
		"Claude confirms its acceptance":                   {[]*Comment{a1, b1, aAgrees, again}, nil, ModelClaude, nil},
		"Claude confirms a recorded round":                 {[]*Comment{a1, b1, aAgrees}, about(a1, b1), ModelClaude, nil},
		"a recorded word of B replaced its counter":        {[]*Comment{a2, a1, b1, b2, names}, about(a2, b2), ModelClaude, names},
		"a recorded word of A left the counter open":       {[]*Comment{b2, a1, b1, a2, names}, about(b2, a2), ModelClaude, nil},
		"a recorded word of A replaced its counter":        {[]*Comment{b2, b1, a1, a2, bNames}, about(b2, a2), ModelCodex, bNames},
		"a recorded word of B left the counter open":       {[]*Comment{a2, b1, a1, b2, bNames}, about(a2, b2), ModelCodex, nil},
		"a question has a later word of the other":         {[]*Comment{a1, b1, a2}, about(a2), ModelCodex, b1},
		"and one of its own from before":                   {[]*Comment{b2, a1, b1, a2}, about(b2, a2), ModelCodex, b1},
		"a question has its newer proposal":                {[]*Comment{a1, b1, b2}, about(b2), ModelCodex, nil},
		"a question has later ones of both":                {[]*Comment{a1, b1, a2, b2}, about(a2, b2), ModelCodex, nil},
		"a question has later ones of both, turned around": {[]*Comment{a1, b1, b2, a2}, about(b2, a2), ModelCodex, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := DecisionOf(tc.comments, tc.questions, tc.author)
			assert.Same(t, tc.want, got)
			if got != nil {
				assert.True(t, DecisionWaits(tc.comments, tc.questions, got.ID.Hex(), ""))
				assert.Same(t, got, DecisionToHoldFor(tc.comments, tc.questions, got.ID.Hex(), ""), "by its id too")
			}
		})
	}
}

// After a finished round only a question makes a comment that starts with "Agree" a proposal.
func TestDecisionToHoldFor(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	round := []*Comment{say("t#s1", "A or B?"), say("t#codex-1", "Agree with A.")}
	for body, want := range map[string]bool{
		"Agree on a name: X or Y?":               true,
		"Agree on a name: X or Y? I recommend X": true,
		"**Agree on a name:**\n\n- **X or Y?**":  true,
		"Agree on a name (X or Y?)":              true,
		"Agreed on A.\n> A or B?\n\nX or Y?":     true,
		"Agree on a name: `X or Y?`":             true,
		"Agree on a name: X or Y?!":              true,
		"Agreed, I do A":                         false,
		"Agreed:\n> A or B?\n\nI do A":           false,
		"Agreed:\n  > A or B?":                   false,
		"Agreed, see https://example.com/?q=1":   false,
	} {
		c := say("t#s1", body)
		assert.Equal(t, want, DecisionToHoldFor(append(round[:2:2], c), nil, c.ID.Hex(), "") != nil, body)
	}
}

// What a hold waits for was settled when it was put: only an answer ends it.
func TestDecisionWaits_AnOldAnswerIsDeleted(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	asked, agrees, name := say("t#s1", "A or B?"), say("t#codex-1", "Agree with A."), say("t#s1", "Agree on a name: X or Y?")
	said := []*Comment{asked, agrees, name}
	assert.Same(t, name, DecisionToHoldFor(said, nil, name.ID.Hex(), ""))
	now := utc.Now()
	agrees.DeletedAt = &now
	assert.True(t, DecisionWaits(said, nil, name.ID.Hex(), ""))
	assert.False(t, DecisionWaits(append(said, say("t#codex-1", "X")), nil, name.ID.Hex(), ""))
}

func TestHeldReason_DecisionWords(t *testing.T) {
	until := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	for want, r := range map[string]HeldReason{
		"the answer to the decision a1b2c3d4":             {Kind: HeldDecision, Ref: "a1b2c3d4e5f6a1b2c3d4e5f6"},
		"A or B, until the decision a1b2c3d4 is answered": {Kind: HeldDecision, Ref: "a1b2c3d4e5f6a1b2c3d4e5f6", Text: "A or B"},
		"the colour of the sign, until Q12 is answered":   {Kind: HeldDecision, Ref: "Q12", Text: "the colour of the sign"},
		"the answer to Q1, until 2099-01-01 00:00 UTC":    {Kind: HeldDecision, Ref: "Q1", Until: &until},
	} {
		assert.Equal(t, want, r.Words())
	}
}

func TestQuestionOpen(t *testing.T) {
	now := utc.Now()
	task := &Task{Questions: []Question{{ID: "Q1"}, {ID: "Q12", AnsweredAt: &now}, {ID: "Q13", Ref: SplitRefPrefix + "x"}, {ID: "Q14", Triage: &QuestionTriage{State: TriageReturned}}}}
	for id, want := range map[string]bool{"Q1": true, "Q12": false, "Q13": false, "Q14": false, "Q": false, "": false, "q1": false} {
		assert.Equal(t, want, task.QuestionOpen(id), id)
	}
	assert.Equal(t, "Q1", task.NewestOpenQuestion(), "the newest without an answer")
	task.Questions = append(task.Questions, Question{ID: "Q15", Triage: &QuestionTriage{State: TriagePending}})
	assert.Equal(t, "Q15", task.NewestOpenQuestion(), "one in triage has no answer yet")
}
