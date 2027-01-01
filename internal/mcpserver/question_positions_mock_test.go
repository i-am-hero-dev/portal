package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// pricesQuestion is a question with two comments as its positions, answered when answer is set.
func pricesQuestion(answer, a, modelA, b, modelB string) map[string]any {
	return askArgs(map[string]any{
		"text": "Keep old prices?", "why": "the shop shows them", "tried": "read the docs", "recommended": "Keep them.", "answer": answer,
		"positions": []map[string]any{{"comment_id": a, "model": modelA}, {"comment_id": b, "model": modelB}},
	})
}

// The owner hears of a decision only when two models disagree; what they agree on is
// stored as a decision and asks nobody.
func TestMCP_AskOwnerOnlyWhenTwoModelsDisagree(t *testing.T) {
	d := taskmodel.CommentDecision
	claude, codex := saidOn(sessionOfClaude, d, 1, "Keep them: half come back."), saidOn(sessionOfCodex, d, 2, "Delete them: they confuse people.")
	own := saidOn(sessionOfClaude, d, 3, "On second thought, delete them.")
	note := saidOn(sessionOfClaude, "comment", 4, "tests pass")
	person := saidOn("alice", d, 5, "a note of the owner")
	person.AuthorType = string(actor.TypeUser)
	proposal, yes := saidOn(sessionOfClaude, d, 6, "Keep them for a month, then delete them."), saidOn(sessionOfCodex, d, 7, "Agree: half come back within a month.")
	atOnce, atOnceYes := saidOn(sessionOfClaude, d, 8, "Keep them."), saidOn(sessionOfCodex, d, 8, "Agree.")
	no := saidOn(sessionOfCodex, d, 9, "On second thought no: delete them.")
	merged := saidOn(sessionOfCodex, d, 10, "Delete them.")
	merged.MergedFrom = "DEMO-2"
	r := newRig(t)
	r.commented(claude, codex, own, note, person, proposal, yes, atOnce, atOnceYes, no, merged)
	r.serve()
	id := func(c *taskmodel.Comment) string { return c.ID.Hex() }

	for name, c := range map[string]struct{ answer, a, modelA, b, modelB, want string }{
		"one model":           {"", id(claude), "Claude", id(codex), "claude opus", "second opinion is of another model"},
		"the short name":      {"", id(claude), "Claude Opus 5.6", id(codex), "Opus 5.6", "second opinion is of another model"},
		"the model id":        {"", id(claude), "Claude Opus 5.6", id(codex), "claude-opus-5-6", "second opinion is of another model"},
		"the tool's name":     {"", id(claude), "GPT Codex", id(codex), "Codex", "second opinion is of another model"},
		"no model":            {"", id(claude), "Claude", id(codex), "  ", "name the model"},
		"one session":         {"", id(claude), "Claude", id(own), "Codex", "of one session"},
		"the owner's comment": {"", id(claude), "Claude", id(person), "Codex", "a comment of an agent"},
		"a plain note":        {"", id(note), "Claude", id(codex), "Codex", "of type decision"},
		"a merged one":        {"", id(claude), "Claude", id(merged), "Codex", "merged into it"},
		"no such comment":     {"", id(claude), "Claude", "65f000000000000000000001", "Codex", "has no comment"},
		"opposite positions":  {"Keep them for a month.", id(claude), "Claude Opus", id(codex), "GPT Codex", "does not agree"},
		"they agree":          {"", id(proposal), "Claude Opus", id(yes), "GPT Codex", "Record it: the same call with answer"},
		"agree, either order": {"", id(yes), "Claude Opus", id(proposal), "GPT Codex", "Record it: the same call with answer"},
		"of one time":         {"", id(atOnce), "Claude Opus", id(atOnceYes), "GPT Codex", "both comments have the same time"},
		"of one time, said":   {"Keep them.", id(atOnceYes), "Claude Opus", id(atOnce), "GPT Codex", "both comments have the same time"},
		"the later word":      {"Keep them.", id(no), "GPT Codex", id(proposal), "Claude Opus", "does not agree"},
	} {
		assert.Contains(t, r.refused("ask_owner", pricesQuestion(c.answer, c.a, c.modelA, c.b, c.modelB)), c.want, name)
	}
	text := r.refused("ask_owner", askArgs(map[string]any{"text": "Keep old prices?", "why": "the shop shows them", "tried": "read the docs", "recommended": "Keep them."}))
	assert.Contains(t, text, "has no positions")

	var got []task.QuestionInput
	r.asks(&got)
	assert.Contains(t, r.must("ask_owner", pricesQuestion("Keep them for a month.", id(yes), "GPT Codex", id(proposal), "Claude Opus")), "nobody is asked")
	require.Len(t, got, 1)
	require.Len(t, got[0].Positions, 2)

	r.asks(&got)
	r.must("ask_owner", pricesQuestion("", id(claude), "Claude Opus", id(codex), "GPT Codex"))
	assert.Equal(t, []taskmodel.Position{
		{CommentID: id(claude), Model: "Claude Opus", Text: "Keep them: half come back."},
		{CommentID: id(codex), Model: "GPT Codex", Text: "Delete them: they confuse people."},
	}, got[0].Positions)
}

// Two models that agree settle a permission within the project: it is stored answered with
// what was recommended, and nobody is asked.
func TestMCP_AskOwnerAnAgreedPermission(t *testing.T) {
	proposal := saidOn(sessionOfClaude, taskmodel.CommentDecision, 1, "Install it: I recommend yes.")
	yes := saidOn(sessionOfCodex, taskmodel.CommentDecision, 2, "Agree: nothing else can check it.")
	no := saidOn(sessionOfCodex, taskmodel.CommentDecision, 3, "No: it can run in a container.")
	install := func(kind string, positions []map[string]any) map[string]any {
		return askArgs(map[string]any{
			"text": "Install the check script?", "why": "the check needs it", "tried": "the script is not there",
			"recommended": "Yes, install it.", "owner_hands": "the install of the check script", "kind": kind, "positions": positions,
		})
	}
	r := newRig(t)
	r.commented(proposal, yes, no)
	r.serve()
	assert.Contains(t, r.refused("ask_owner", install("install", nil)), "two models settle the kind install")
	assert.Contains(t, r.refused("ask_owner", install("", nil)), "owner_hands needs a kind")

	var got []task.QuestionInput
	r.asks(&got)
	assert.Contains(t, r.must("ask_owner", install("install", twoOf(proposal, yes))), "nobody is asked")
	assert.Equal(t, []string{"Yes, install it.", taskmodel.ByOrchestrator, taskmodel.KindInstall}, []string{got[0].Answer, got[0].RecordedBy, got[0].Kind})

	r.asks(&got)
	assert.Contains(t, r.must("ask_owner", install("install", twoOf(proposal, no))), "the owner sees them")
	assert.Empty(t, got[0].Answer, "they disagree, the owner decides")
}
