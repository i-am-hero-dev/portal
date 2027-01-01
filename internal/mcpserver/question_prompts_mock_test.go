package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// An agreement about a prompt of iamhero needs the word of the model that the hold on it
// waits for, or of both when a person held it: one model alone records nothing.
func TestMCP_AskOwnerAPromptNeedsBothSides(t *testing.T) {
	d, limit := taskmodel.CommentDecision, taskmodel.ReviewLimitAuthor
	held, other := saidOn(limit, d, 1, "Accept it?"), saidOn(limit, d, 2, "And this?")
	codexAgrees := saidOn(sessionOfCodex, d, 3, "Agree, accept it")
	claudeAgrees := saidOn(sessionOfClaude, d, 4, "Agree, accept it")
	names := saidOn(sessionOfCodex, d, 5, "Agree on "+held.ID.Hex())
	keep := saidOn(sessionOfClaude, d, 6, "Keep going: a blocker is open")
	before := saidOn(sessionOfClaude, taskmodel.CommentReview, 1, "review: ok")
	sameTime := saidOn(sessionOfClaude, taskmodel.CommentReview, 1, "review: ok")
	sameTime.CreatedAt = held.CreatedAt.Add(time.Millisecond)
	const lacks = "only one model spoke"

	for name, c := range map[string]struct {
		holder  string
		a, b    *taskmodel.Comment
		answer  string
		refused string
	}{
		"Codex holds and agrees":                    {taskmodel.ModelCodex, held, codexAgrees, "Accept it.", "of the model that the hold on it waits for"},
		"Codex holds, Claude agrees":                {taskmodel.ModelCodex, held, claudeAgrees, "Accept it.", ""},
		"a person holds, Codex agrees":              {"", held, codexAgrees, "Accept it.", lacks},
		"another prompt, the held named":            {taskmodel.ModelCodex, other, names, "Accept it.", lacks},
		"a person, another prompt":                  {"", other, names, "Accept it.", lacks},
		"a disagreement asks the owner":             {"", held, keep, "", ""},
		"a review one millisecond after the prompt": {"", sameTime, names, "Accept it.", ""},
		"a review in the millisecond of the prompt": {"", before, names, "Accept it.", lacks},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.work.HeldBy = &taskmodel.HeldReason{Kind: taskmodel.HeldDecision, Ref: held.ID.Hex(), By: c.holder}
			r.commented(held, other, c.a, c.b)
			r.serve()
			q := map[string]any{
				"text": "Accept it?", "why": "the reviews stop", "tried": "both comments", "recommended": "Accept it.", "answer": c.answer,
				"positions": []map[string]any{{"comment_id": c.a.ID.Hex(), "model": "Claude Opus"}, {"comment_id": c.b.ID.Hex(), "model": "GPT Codex"}},
			}
			if c.a.AuthorID == limit {
				q["positions"] = []map[string]any{{"comment_id": c.a.ID.Hex(), "model": "iamhero"}, {"comment_id": c.b.ID.Hex(), "model": "the reply"}}
			}
			if c.refused != "" {
				assert.Contains(t, r.refused("ask_owner", askArgs(q)), c.refused)
				return
			}
			var got []task.QuestionInput
			r.asks(&got)
			r.must("ask_owner", askArgs(q))
		})
	}
}
