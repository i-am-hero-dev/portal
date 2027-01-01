package automerge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestCritical_OnlyACriticalTask(t *testing.T) {
	for priority, want := range map[string][]string{
		taskmodel.PriorityCritical: {"critical", "ci"}, // in this order: ci starts the run
		taskmodel.PriorityHigh:     {"ci"},
		taskmodel.PriorityMedium:   {"ci"},
		"":                         {"ci"},
	} {
		t.Run(priority, func(t *testing.T) {
			w := labelWorld(t)
			w.tasks.task.Priority = priority
			for range 3 {
				w.run(t)
			}
			assert.Equal(t, want, w.gh.repo.puts)
		})
	}
}

func TestCritical_IsThereAlready(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.gh.repo.pr.Labels = []string{"Critical"} // from an earlier commit
	w.run(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.puts)
}

func TestCritical_RaisedAfterTheChecksWereAskedFor(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityMedium
	w.run(t)
	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(Check{Name: "build", Status: "queued", AppID: GitHubActionsAppID}))
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.gh.repo.labelDown = errors.New("502")
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Equal(t, []string{"ci"}, w.gh.repo.puts, "GitHub failed")
	w.run(t)
	w.run(t)
	assert.Equal(t, []string{"ci", "critical"}, w.gh.repo.puts)
	assert.Equal(t, []string{"ci", "critical"}, w.gh.repo.pr.Labels, "ci stays on, so nothing is cancelled")
	assert.Empty(t, w.tasks.comments)
}

func TestCritical_LoweredTakesItOff(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.run(t)
	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(Check{Name: "build", Status: "queued", AppID: GitHubActionsAppID}))
	w.tasks.task.Priority = taskmodel.PriorityHigh
	w.gh.repo.unlabelErr = errors.New("502")
	assert.Equal(t, ActionWait, w.run(t).Action)
	w.gh.repo.unlabelErr = nil
	w.run(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
	assert.Equal(t, []string{"critical", "ci"}, w.gh.repo.puts, "nothing starts anew")
}

// The label came by hand, or the task was lowered before a new commit.
func TestCritical_IsOffBeforeTheChecksOfAnotherTask(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityMedium
	w.gh.repo.pr.Labels = []string{"critical"}
	w.gh.repo.unlabelErr = errors.New("502")
	assert.Equal(t, Result{Action: ActionWait, Reason: labelWait}, w.run(t))
	assert.Empty(t, w.gh.repo.puts, "its build would take the runner")
	w.gh.repo.unlabelErr = nil
	assert.Equal(t, ciPutWait, w.run(t).Reason)
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
}

func TestCritical_NotBeforeTheOK(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.gh.repo.pr.Draft = true
	w.run(t)
	assert.Empty(t, w.gh.repo.puts)
}

// Without its mark the build would start behind the others, so the checks are not asked for.
func TestCritical_GitHubFails(t *testing.T) {
	for name, fail := range map[string]func(w *world){
		"refused for now":    func(w *world) { w.gh.repo.labelDown = errors.New("502") },
		"the answer is lost": func(w *world) { w.gh.repo.labelFail = errors.New("timeout") },
	} {
		t.Run(name, func(t *testing.T) {
			w := labelWorld(t)
			w.tasks.task.Priority = taskmodel.PriorityCritical
			fail(w)
			assert.Equal(t, Result{Action: ActionWait, Reason: labelWait}, w.run(t))
			assert.NotContains(t, w.gh.repo.pr.Labels, "ci")
			assert.Equal(t, ciPutWait, w.run(t).Reason)
			assert.Equal(t, []string{"critical", "ci"}, w.gh.repo.puts)
		})
	}
}

func TestCritical_ANewRunGoesByThePriorityToo(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.gh.repo.puts = nil
	w.gh.repo.labelDown = errors.New("502")
	w.run(t)
	assert.Empty(t, w.gh.repo.puts, "no run for the wrong runner")
	w.run(t)
	assert.Equal(t, []string{"critical", "ci"}, w.gh.repo.puts)
}

// The owner lowers the task while the look is under way.
func TestCritical_ChangedDuringTheLook(t *testing.T) {
	w := labelWorld(t)
	w.tasks.task.Priority = taskmodel.PriorityCritical
	w.gh.repo.reading = func() { w.tasks.task.Priority = taskmodel.PriorityLow }
	w.run(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.puts)
}

func TestCritical_AsTheLabelOfTheChecks(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.rules.CI.Label = "critical"
	w.run(t)
	w.run(t)
	assert.Equal(t, []string{"critical"}, w.gh.repo.puts)
	assert.Equal(t, []string{"critical"}, w.gh.repo.pr.Labels)
}
