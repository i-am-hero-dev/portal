package publiclimit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A runner that used up its budget still says that it and its runs are alive.
func TestEarly_ARunnerOverItsBudgetStillBeats(t *testing.T) {
	app := newApp(DefaultRules(budget))
	status := func(path string) int {
		return get(t, app, path, "", "runner-token").StatusCode
	}
	for range budget.API {
		status("/api/runner/v1/runs/r1/events")
	}
	assert.Equal(t, 429, status("/api/runner/v1/runs/r1/events"), "the budget is used up")
	for _, path := range []string{"/api/runner/v1/hello", "/api/runner/v1/runs/r1/report", "/API/runner/v1/runs/r1/report/"} {
		assert.Equal(t, 200, status(path), path)
	}
	for _, path := range []string{"/api/runner/v1/lease", "/api/runner/v1/runs/r1/report/x", "/api/runner/v1/runs/a/b/report"} {
		assert.Equal(t, 429, status(path), path)
	}
	for range budget.Beat - 3 { // three beats passed above
		assert.Equal(t, 200, status("/api/runner/v1/hello"))
	}
	assert.Equal(t, 429, status("/api/runner/v1/hello"), "the beats have a limit too")
}

// Another budget reaches both rules.
func TestEarly_TheRunnerBudgetIsTheGivenOne(t *testing.T) {
	app := newApp(DefaultRules(RunnerBudget{API: 3, Beat: 2}))
	for path, limit := range map[string]int{"/api/runner/v1/poll": 3, "/api/runner/v1/hello": 2} {
		for range limit {
			require.Equal(t, 200, get(t, app, path, "", "runner-token").StatusCode, path)
		}
		assert.Equal(t, 429, get(t, app, path, "", "runner-token").StatusCode, path)
	}
}
