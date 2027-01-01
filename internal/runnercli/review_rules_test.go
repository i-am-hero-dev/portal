package runnercli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// An open session gets no message of the runner: it reads the guide and the skill of
// the plugin. They hold the rules of the hosted prompt.
func TestReviewRules_TheSameForOpenSessions(t *testing.T) {
	hosted := codexCommitPrompt(&proto.Run{TaskKey: "DEMO-1", ReviewCommit: "2222222222", Repos: []string{"acme/shop"}}) + passesOf(t, nil).next(found("a"), 0)
	texts := map[string]string{"the hosted prompt": hosted}
	for name, file := range map[string]string{
		"the guide": "../mcpserver/guide.md",
		"the skill": "../../plugin/plugins/iamhero/skills/iamhero-work/SKILL.md",
	} {
		raw, err := os.ReadFile(file) //nolint:gosec // a file of this repo
		if errors.Is(err, fs.ErrNotExist) && name == "the skill" {
			t.Log("the plugin is not in this tree")
			continue
		}
		require.NoError(t, err)
		texts[name] = string(raw)
	}
	for name, text := range texts {
		text = strings.ToLower(strings.Join(strings.Fields(text), " "))
		for rule, words := range map[string][]string{
			"the table":      {"build a table before you judge", "each event kind, tool call, retry and timer", "duplicate, late, missing, reordered", `"checked, holds"`},
			"the root cause": {"by root cause", "one root cause is one finding", "one structural fix"},
			"the severity":   {"grade by impact"},
			"look again":     {"not in "},
		} {
			for _, w := range words {
				require.Contains(t, text, w, "%s: %s", name, rule)
			}
		}
		if name != "the hosted prompt" { // there the runner counts
			require.Contains(t, text, fmt.Sprintf("at most %d passes", maxPasses), name)
		}
	}
}
