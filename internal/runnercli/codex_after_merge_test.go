package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Every round of a commit review, by Codex or by Claude, has the rule for a step that
// only the merged or deployed change allows, and the bounds of what it drops.
func TestVerdictRules_AStepAfterTheMerge(t *testing.T) {
	t.Parallel()
	earlier := &model.EarlierBack{SHA: "abcdef1", Points: []string{"[blocker] set the project setting on production"}}
	for name, r := range map[string]*proto.Run{
		"first":       {},
		"after back":  {ReviewEarlier: earlier},
		"a known fix": {ReviewEarlier: earlier, ReviewFix: "abcdef2 fix the setting"},
	} {
		for _, pipeline := range []string{model.CodexPipeline, model.SessionPipeline} {
			t.Run(name+" "+pipeline, func(t *testing.T) {
				t.Parallel()
				r := *r
				r.TaskKey, r.Title, r.TaskData, r.Pipeline = "DEMO-1", "prices", "the task", pipeline
				r.ReviewTasks, r.ReviewCommit, r.Repos = []string{"DEMO-1"}, "1234567", []string{"acme/shop"}
				p := codexPrompt(&r)
				rules, _, _ := strings.Cut(p, "Everything below,")
				for _, want := range []string{
					"can only be done once this change is merged or deployed",
					`is no point and no reason for a "back", also when the done criteria or a scenario name it`,
					`put it into "not_checked" with that key`,
					`put it into "follow_ups" as a should whose text begins with "After the deploy:"`,
					"What the branch itself could contain stays a point",
					"takes no other point away: an open point that is no step after the merge stays open unless a decision in force or a person took it out",
					"A measurement on production that has to wait", // the older rule stays
				} {
					assert.Contains(t, rules, want, "the hub's rules, not the task data")
				}
			})
		}
	}
}
