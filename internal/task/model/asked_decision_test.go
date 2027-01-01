package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// What the hold waits for and what the orchestrator asks for is the same word.
func TestAskedDecision_OfAHold(t *testing.T) {
	const claude, codex = "t#s1", "t#codex-1"
	say := func(author, body string) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
	}
	prompt, newer := say(ReviewLimitAuthor, "Accept it?"), say(ReviewLimitAuthor, "And now?")
	agree, against := say(codex, "Agree"), say(codex, "Keep going.")
	yes, no := say(claude, "Agree"), say(claude, "Keep going.")
	person := say("alice", "Accept it")
	person.AuthorType = string(actor.TypeUser)
	fresh := say(codex, "A or B?")

	hold := func(c *Comment, by string) *Task {
		r := &HeldReason{Kind: HeldDecision, Ref: c.ID.Hex(), By: by}
		return &Task{HeldBy: r, PromptHolds: Prompts{r.Ref: by}}
	}
	// after is the task when its hold was lifted, or replaced by one for another reason.
	after := func(t *Task, by *HeldReason) *Task { t.HeldBy = by; return t }
	inTriage := hold(prompt, ModelCodex)
	inTriage.Questions = []Question{{ID: "Q1", Triage: &QuestionTriage{State: TriagePending}, Positions: []Position{{CommentID: prompt.ID.Hex()}}}}
	old := hold(prompt, "")
	old.PromptHolds = nil

	for name, tc := range map[string]struct {
		task  *Task
		said  []*Comment
		want  *Comment
		waits string
	}{
		"nobody holds":                       {&Task{}, []*Comment{prompt}, prompt, ModelCodex},
		"nobody holds, Claude agrees":        {&Task{}, []*Comment{prompt, yes}, prompt, ModelCodex},
		"Claude holds":                       {hold(prompt, ModelClaude), []*Comment{prompt}, prompt, ModelCodex},
		"Claude holds and agrees":            {hold(prompt, ModelClaude), []*Comment{prompt, yes}, prompt, ModelCodex},
		"Claude holds, Codex agrees":         {hold(prompt, ModelClaude), []*Comment{prompt, agree}, nil, ""},
		"Codex holds":                        {hold(prompt, ModelCodex), []*Comment{prompt}, prompt, ModelClaude},
		"Codex holds and agrees":             {hold(prompt, ModelCodex), []*Comment{prompt, agree}, prompt, ModelClaude},
		"Codex holds and is against":         {hold(prompt, ModelCodex), []*Comment{prompt, against}, against, ModelClaude},
		"Codex holds, Claude agrees":         {hold(prompt, ModelCodex), []*Comment{prompt, yes}, nil, ""},
		"Codex holds, Claude is against":     {hold(prompt, ModelCodex), []*Comment{prompt, no}, nil, ""},
		"Codex, then Claude":                 {hold(prompt, ModelCodex), []*Comment{prompt, agree, yes}, nil, ""},
		"Codex holds, a person decides":      {hold(prompt, ModelCodex), []*Comment{prompt, person}, nil, ""},
		"answered, then another hold":        {after(hold(prompt, ModelCodex), &HeldReason{Kind: HeldOther}), []*Comment{prompt, yes}, nil, ""},
		"lifted, Codex agrees":               {after(hold(prompt, ModelCodex), nil), []*Comment{prompt, agree}, prompt, ModelClaude},
		"a newer prompt":                     {hold(prompt, ModelCodex), []*Comment{prompt, newer}, prompt, ModelClaude},
		"a newer prompt after the answer":    {hold(prompt, ModelCodex), []*Comment{prompt, yes, newer}, newer, ModelCodex},
		"a prompt after a decision of Codex": {hold(fresh, ModelCodex), []*Comment{fresh, prompt}, fresh, ModelClaude},
		"a person holds":                     {hold(prompt, ""), []*Comment{prompt}, prompt, ModelCodex},
		"a person holds, Claude agrees":      {hold(prompt, ""), []*Comment{prompt, yes}, nil, ""},
		"a person holds, Codex agrees":       {hold(prompt, ""), []*Comment{prompt, agree}, nil, ""},
		"held before it was kept":            {old, []*Comment{prompt, yes}, nil, ""},
		"a question about it is sorted":      {inTriage, []*Comment{prompt}, nil, ""},
		"the comment is deleted":             {hold(prompt, ModelCodex), nil, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, waits := tc.task.AskedDecision(tc.said)
			assert.Equal(t, tc.waits, waits)
			assert.Same(t, tc.want, got)
			id, _ := tc.task.HeldBy.DecisionComment()
			if tc.task.HeldBy != nil && len(tc.task.Questions) == 0 && DecisionWaits(tc.said, nil, id.Hex(), tc.task.HeldBy.By) {
				assert.NotNil(t, got, "the task is held and nobody is asked")
			}
		})
	}

	settled := func(t *Task, said ...*Comment) [][]*Comment {
		return SettledDecisions(said, t.Questions, t.Prompts())
	}
	assert.Equal(t, [][]*Comment{{prompt, yes}}, settled(hold(prompt, ModelCodex), prompt, yes))
	assert.Empty(t, settled(hold(prompt, ModelCodex), prompt, agree), "it agrees with itself")
	assert.Empty(t, settled(hold(prompt, ""), prompt, yes), "one model alone")
	said := []*Comment{prompt, yes}
	assert.Len(t, CurrentDecisions(said, nil, hold(prompt, ModelCodex).Prompts()), 1)
}
