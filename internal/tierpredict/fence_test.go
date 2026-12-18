package tierpredict

import (
	"testing"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/promptfence/fencetest"
)

// Title, description and scenarios are written by agents and webhooks: no
// closing-marker variant in them may end the task block.
func TestPrompt_NoTaskTextClosesItsBlock(t *testing.T) {
	for _, c := range fencetest.Hostile(taskFence) {
		tk := &taskmodel.Task{Title: "t " + c, Description: "d " + c, Scenarios: []taskmodel.Scenario{{ID: "S1", Text: "s " + c}}}
		fencetest.Sealed(t, taskFence, Prompt(tk, tasktier.Builtin()), c)
		// The tier list is written by people (project, user or repo sets).
		set := tasktier.Set{{Name: "x" + c, Describe: "d " + c}}
		fencetest.Sealed(t, taskFence, Prompt(tk, set), c)
	}
}
