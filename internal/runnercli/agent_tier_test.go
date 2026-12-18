package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
)

func TestAgentPrompt_TierNote(t *testing.T) {
	r := &proto.Run{TaskKey: "HERO-9", Title: "x", TierNote: "Task tier: fix.\nPaths of other tiers: contract: db/**."}
	a := &AgentRun{Run: r, Workspace: "/w"}
	p := a.prompt()
	assert.Contains(t, p, "\nTask tier: fix. Paths of other tiers: contract: db/**.", "one line after the rules")

	a.Run = &proto.Run{TaskKey: "HERO-9", Title: "x"}
	assert.NotContains(t, a.prompt(), "Task tier", "no note from an older hub")

	a.Run = &proto.Run{TaskKey: "HERO-9", Title: "x", TierNote: strings.Repeat("a", 5000)}
	assert.Less(t, len(a.prompt()), 5000)
}
