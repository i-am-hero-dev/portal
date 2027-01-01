package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// A manual scenario that waits for a task of its own does not keep this one open. A failed
// one does, and nothing but a manual one is left to another task.
func TestNotClosable_ACheckTask(t *testing.T) {
	for _, c := range []struct {
		tag, answer   string
		checked, asks bool
		closes        bool
	}{
		{"manual", "", true, true, true},
		{"manual", "not_run", true, true, true},
		{"manual", "", false, true, false},
		{"manual", "fail", true, false, false},
		{"manual", "partial", true, false, false},
		{"manual", "pass", false, false, true},
		{"prod", "", true, false, false},
	} {
		t.Run(c.tag+" "+c.answer, func(t *testing.T) {
			f := closable()
			if c.checked {
				f.Checked = []string{"S1"}
			}
			f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: c.tag}}
			if c.answer != "" {
				f.Task.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: c.answer}}
			}
			assert.Equal(t, c.asks, f.AsksCheckTask())
			assert.Equal(t, c.closes, len(NotClosable(f)) == 0, NotClosable(f))
		})
	}
}

// The check stands for the scenarios that its link names, not for the others and not for
// one that came later.
func TestNotClosable_ACheckTaskCoversWhatItNames(t *testing.T) {
	f := closable()
	f.Checked = []string{"S1"}
	f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual"}}
	assert.Empty(t, NotClosable(f))
	f.Task.Scenarios = append(f.Task.Scenarios, taskmodel.Scenario{ID: "S11", Tag: "manual"})
	assert.Equal(t, []string{"scenario S11 (@manual) has no answer that passes (a task that checks it later names it in `scenarios` of its checks link)"}, NotClosable(f))
}
