package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Every commit review names its number in the hub's rules, before the data, also that
// of a known fix; from the second on it says that only a blocker sends the task back.
func TestCodexPrompt_NamesTheRound(t *testing.T) {
	earlier := &model.EarlierBack{SHA: "abcdef1", Points: []string{"[should] no test"}}
	for name, r := range map[string]*proto.Run{
		"first":       {ReviewRound: 1},
		"after back":  {ReviewEarlier: earlier, ReviewRound: 3},
		"a known fix": {ReviewEarlier: earlier, ReviewFix: "abcdef2 add the test", ReviewRound: 3},
		"after an ok": {ReviewRound: 2},
	} {
		r.TaskKey, r.Title, r.TaskData, r.Pipeline = "DEMO-1", "prices", "the task", model.CodexPipeline
		r.ReviewTasks, r.ReviewCommit, r.Repos = []string{"DEMO-1"}, "1234567", []string{"acme/shop"}
		rules, _, _ := strings.Cut(codexPrompt(r), "Everything below,")
		assert.Contains(t, rules, "This is review number", name)
		assert.Contains(t, rules, shouldIs, name)
		assert.Equal(t, r.ReviewRound >= 2, strings.Contains(rules, laterRounds), name)
		last := verdictPrompt(&reviewPasses{TaskKey: "DEMO-1", Round: r.ReviewRound, Passes: []pass{{}}})
		assert.Equal(t, r.ReviewRound >= 2, strings.Contains(last, laterRounds), "%s, the last message", name)
	}
}
