package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// A question says that two models agreed on a prompt: that counts only when the reply is of
// the model that the hold on it waits for.
func TestAskedDecision_ARecordOfOneModel(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	prompt, claude, codex := say(ReviewLimitAuthor, "Accept it?"), say("t#s1", "Agree"), say("t#codex-1", "Agree")
	for name, c := range map[string]struct {
		by      string
		reply   *Comment
		with    string
		waits   bool
		settled bool
	}{
		"Codex holds and agrees":            {ModelCodex, codex, AnswerAgreed, true, false},
		"Codex holds, Claude agrees":        {ModelCodex, claude, AnswerAgreed, false, true},
		"Claude holds and agrees":           {ModelClaude, claude, AnswerAgreed, true, false},
		"Claude holds, Codex agrees":        {ModelClaude, codex, AnswerAgreed, false, true},
		"a person holds, Codex agrees":      {"", codex, AnswerAgreed, false, false},
		"a person holds, Claude agrees":     {"", claude, AnswerAgreed, false, false},
		"Codex agrees, the owner is asked":  {ModelCodex, codex, "", false, false},
		"Codex agrees, the owner had to do": {ModelCodex, codex, AnswerOwn, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			said := []*Comment{prompt, c.reply}
			task := &Task{Questions: []Question{{ID: "Q1", AnsweredWith: c.with, Positions: []Position{{CommentID: prompt.ID.Hex()}, {CommentID: c.reply.ID.Hex()}}}}}
			task.SetHeldBy(&HeldReason{Kind: HeldDecision, Ref: prompt.ID.Hex(), By: c.by})
			assert.Equal(t, c.waits, DecisionWaits(said, task.Questions, prompt.ID.Hex(), c.by))
			asked, waits := task.AskedDecision(said)
			assert.Equal(t, c.waits, asked != nil)
			if c.waits {
				assert.Equal(t, otherModel(c.by), waits)
			}
			assert.Equal(t, c.settled, len(SettledDecisions(said, task.Questions, task.Prompts())) == 1)
		})
	}
	nobody := &Task{Questions: []Question{{ID: "Q1", AnsweredWith: AnswerAgreed, Positions: []Position{{CommentID: prompt.ID.Hex()}, {CommentID: claude.ID.Hex()}}}}}
	assert.Len(t, SettledDecisions([]*Comment{prompt, claude}, nobody.Questions, nobody.Prompts()), 1, "nobody held it: what is stored stands")
}

func TestPrompts_OutliveTheLog(t *testing.T) {
	first, second := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	hold := func(id, by string) *HeldReason { return &HeldReason{Kind: HeldDecision, Ref: id, By: by} }
	task := &Task{HeldBy: hold(first, ModelCodex)} // from before it was kept
	assert.Equal(t, Prompts{first: ModelCodex}, task.Prompts())
	task.SetHeldBy(hold(second, ""))
	for range MaxHeldLog + 1 {
		task.SetHeldBy(&HeldReason{Kind: HeldOther})
		task.LogHold(HeldChange{})
	}
	task.SetHeldBy(nil)
	assert.Equal(t, Prompts{first: ModelCodex, second: ""}, task.Prompts())
	task.SetHeldBy(hold(second, ModelClaude))
	assert.Equal(t, Prompts{first: ModelCodex, second: ModelClaude}, task.Prompts(), "the newest hold on it counts")
}

// The question has another prompt among its positions, one that nobody held, and the answer
// names the held one: that is about the held one too, and takes the word of both models.
func TestAskedDecision_ARecordThatNamesThePrompt(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	held, other := say(ReviewLimitAuthor, "Accept it?"), say(ReviewLimitAuthor, "And this?")
	agree := "Agree on " + held.ID.Hex()
	codex, claude, own := say("t#codex-1", agree), say("t#s1", agree), say("t#s1", "On "+held.ID.Hex()+": accept it")
	for name, c := range map[string]struct {
		by          string
		first, last *Comment
		one, waits  bool
	}{
		"Codex holds and agrees":        {ModelCodex, other, codex, true, true},
		"Codex holds, Claude agrees":    {ModelCodex, other, claude, true, false},
		"Claude holds and agrees":       {ModelClaude, other, claude, true, true},
		"a person holds, Codex agrees":  {"", other, codex, true, false},
		"a person holds, both agree":    {"", own, codex, false, false},
		"Codex holds, both agree":       {ModelCodex, own, codex, false, false},
		"Codex holds, and speaks twice": {ModelCodex, say("t#codex-2", "Accept it"), codex, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			all := []*Comment{other, held, c.last}
			if c.first != other {
				all = []*Comment{held, c.first, c.last}
			}
			said := []*Comment{c.first, c.last}
			now := utc.Now()
			task := &Task{Questions: []Question{{ID: "Q1", Answer: "Yes", AnsweredAt: &now, AnsweredWith: AnswerAgreed, Positions: []Position{{CommentID: c.first.ID.Hex()}, {CommentID: c.last.ID.Hex()}}}}}
			task.SetHeldBy(&HeldReason{Kind: HeldDecision, Ref: held.ID.Hex(), By: c.by})
			assert.Equal(t, c.one, task.Prompts().OneModel(said, all))
			assert.Equal(t, c.waits, DecisionWaits(all, task.Questions, held.ID.Hex(), c.by))
			assert.Equal(t, !c.one, limitSettled(all, task.Prompts().Agreed(all, task.Questions), held))
			asked, waits := task.AskedDecision(all)
			if c.waits {
				assert.NotNil(t, asked, "the prompt, or what its holder said after it")
				assert.Equal(t, otherModel(c.by), waits)
			} else {
				assert.NotEqual(t, held, asked)
			}
		})
	}
}

// A comment of a stored agreement was deleted. What is left has to hold the word that the
// prompt waits for; a reply that is no part of the agreement counts as always.
func TestAskedDecision_ADeletedPosition(t *testing.T) {
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	held, other := say(ReviewLimitAuthor, "Accept it?"), say(ReviewLimitAuthor, "And this?")
	agree := "Agree on " + held.ID.Hex()
	codex, claude, review := say("t#codex-1", agree), say("t#s1", agree), say("t#s1", "review: ok")
	review.Type = CommentReview
	old, merged := say("t#s1", "review: ok"), say("t#s1", "Agree")
	old.Type, old.CreatedAt = CommentReview, held.CreatedAt.Add(-time.Hour)
	merged.MergedFrom = "DEMO-2"
	for name, c := range map[string]struct {
		by             string
		positions      []*Comment
		gone           *Comment
		later          *Comment
		waits, settled bool
	}{
		"named by the holder, the other prompt is gone":  {ModelCodex, []*Comment{other, codex}, other, nil, true, false},
		"named by the holder, that comment is gone":      {ModelCodex, []*Comment{other, codex}, codex, nil, true, false},
		"named for a person, the other prompt is gone":   {"", []*Comment{other, codex}, other, nil, false, false},
		"given with the holder's reply, which is gone":   {ModelCodex, []*Comment{held, codex}, codex, nil, true, false},
		"given with a good reply, which is gone":         {ModelCodex, []*Comment{held, claude}, claude, nil, true, false},
		"given for a person, the reply is gone":          {"", []*Comment{held, codex}, codex, nil, true, false},
		"the reply is gone, the other model says it now": {ModelCodex, []*Comment{held, codex}, codex, claude, false, false},
		"both spoke, the word of the holder is gone":     {ModelCodex, []*Comment{codex, claude}, codex, nil, false, false},
		"nothing is gone, one side is a review":          {ModelCodex, []*Comment{review, codex}, nil, nil, false, true},
		"a review from before the prompt":                {ModelCodex, []*Comment{old, codex}, nil, nil, true, false},
		"a comment of a merged task":                     {ModelCodex, []*Comment{held, merged}, nil, nil, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			now := utc.Now()
			q, all := Question{ID: "Q1", Answer: "Yes", AnsweredAt: &now, AnsweredWith: AnswerAgreed}, []*Comment{held}
			for _, s := range c.positions {
				q.Positions = append(q.Positions, Position{CommentID: s.ID.Hex()})
				if s != held && s != c.gone {
					all = append(all, s)
				}
			}
			if c.later != nil {
				all = append(all, c.later)
			}
			task := &Task{Questions: []Question{q}}
			task.SetHeldBy(&HeldReason{Kind: HeldDecision, Ref: held.ID.Hex(), By: c.by})
			assert.Equal(t, c.waits, DecisionWaits(all, task.Questions, held.ID.Hex(), c.by))
			assert.Equal(t, c.settled, limitSettled(all, task.Prompts().Agreed(all, task.Questions), held))
		})
	}
}

// Nobody held the prompt: any word that is left settles it, none does not.
func TestAskedDecision_ADeletedReplyOnAPromptNobodyHeld(t *testing.T) {
	now := utc.Now()
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	prompt, reply := say(ReviewLimitAuthor, "Accept it?"), say("t#codex-1", "Agree")
	task := &Task{Questions: []Question{{ID: "Q1", Answer: "Yes", AnsweredAt: &now, AnsweredWith: AnswerAgreed, Positions: []Position{{CommentID: prompt.ID.Hex()}, {CommentID: reply.ID.Hex()}}}}}
	for left, all := range map[bool][]*Comment{true: {prompt, reply}, false: {prompt}} {
		assert.Equal(t, !left, DecisionWaits(all, task.Questions, prompt.ID.Hex(), ""))
		assert.Equal(t, left, limitSettled(all, task.Prompts().Agreed(all, task.Questions), prompt))
		asked, _ := task.AskedDecision(all)
		assert.Equal(t, !left, asked != nil)
	}
}
