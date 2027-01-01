package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/tasktier"
)

func TestAgentPrompt_TierNote(t *testing.T) {
	r := &proto.Run{TaskKey: "HERO-9", Title: "x", TierNote: "Task tier: fix.\nPaths of other tiers: contract: db/**."}
	a := &AgentRun{Run: r, Workspace: "/w"}
	p := a.Prompt()
	assert.Contains(t, p, "\nTask tier: fix. Paths of other tiers: contract: db/**.", "one line after the rules")

	a.Run = &proto.Run{TaskKey: "DEMO-9", Title: "x", TierNote: "Task tier: fix. Before the hand-over run `npm test -- --changed`. The full suite is the project's CI."}
	assert.Contains(t, a.Prompt(), "run `npm test -- --changed`. The full suite is the project's CI.", "the project's own command, as it wrote it")

	a.Run = &proto.Run{TaskKey: "DEMO-9", Title: "x", TierNote: "Before the hand-over run `pytest 'tests/a  b.py'`.\r\nThen go on.\n"}
	assert.Contains(t, a.Prompt(), "run `pytest 'tests/a  b.py'`.  Then go on.", "two spaces are part of the file's name")

	a.Run = &proto.Run{TaskKey: "HERO-9", Title: "x"}
	assert.NotContains(t, a.Prompt(), "hand-over run", "a hub that names no tests")
	assert.NotContains(t, a.Prompt(), "Task tier", "no note from an older hub")

	a.Run = &proto.Run{TaskKey: "HERO-9", Title: "x", TierNote: strings.Repeat("a", 5000)}
	assert.Less(t, len(a.Prompt()), 5000)
}

// The suite is the CI's: no reviewer is told to run it.
func TestReviewPrompts_RunNoSuite(t *testing.T) {
	r := &proto.Run{TaskKey: "DEMO-9", Title: "x", Review: &proto.ReviewJob{Kind: tasktier.ReviewCheck, SHA: strings.Repeat("a", 40)}}
	for _, p := range []string{reviewPrompt(r, "/w", "/w/diff", "/w/findings.json", 1), commitPrompt(r, &commitSource{})} {
		assert.Contains(t, p, "Do not run the test suite, the project's CI does: run only the single test that a finding needs.")
		assert.NotContains(t, p, "%!")
	}
}
