package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestPrompts_ReadFirst(t *testing.T) {
	const block, brief, full = "Read first: DEMO-9.\nEpic: DEMO-1.", `get_task {"task_key":"DEMO-9","view":"brief"}`, `get_task {"task_key":"DEMO-9","comments":true}`
	for _, repos := range [][]string{nil, {"acme/app"}} {
		prompts := func(text string) map[string]string {
			r := &proto.Run{TaskKey: "DEMO-9", Title: "x", Mode: model.ModeAuto, Repos: repos, ReadFirst: text}
			return map[string]string{
				"auto":     (&AgentRun{Run: r, Workspace: "/w"}).Prompt(),
				"hands-on": (&HandsOn{Run: r, Folder: "/w"}).prompt(),
				"hosted":   strings.Join(taskArgs(r, "/w", ""), "\n"),
			}
		}
		for name, got := range prompts(block) {
			assert.Contains(t, got, "\n\n"+block, name)
			assert.Contains(t, got, brief, name)
			assert.NotContains(t, got, full, name)
			assert.NotContains(t, got, "%!", name)
		}
		for name, got := range prompts("") { // an older hub
			assert.Contains(t, got, full, name)
			assert.NotContains(t, got, brief, name)
		}
	}
	assert.Len(t, []rune(readFirst(&proto.Run{ReadFirst: strings.Repeat("ї", 5000)})), maxReadFirst+2)
}
