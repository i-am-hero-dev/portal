package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
)

// The first message of a run says in one line why no new task starts.
func TestStartOwn_SaysTheLimit(t *testing.T) {
	w := newWorld(t)
	w.nobody = []orchestrator.Unassigned{{TaskKey: "DEMO-4", Priority: "low", Step: orchestrator.StepStart}}
	w.pulls = 99
	assert.Contains(t, w.prompted(), "\n- New tasks: at the limit of open pull requests: 99. Start or move none that is not critical.\n")
}

// With no session listed the limit is 0: nothing may tell the run to start every task.
func TestStartOwn_NoSessionListedAtTheLimit(t *testing.T) {
	for want, fail := range map[string]error{
		"at the limit of open pull requests: 0": nil,
		"open pull requests not counted":        errors.New("no answer"),
	} {
		w := newWorld(t)
		w.nobody = []orchestrator.Unassigned{{TaskKey: "DEMO-4", Priority: "low", Step: orchestrator.StepStart}}
		w.pullsErr = fail
		r := w.runners()
		w.on()
		w.set.Sessions = nil
		_, err := w.svc.StartOwn(w.ctx, w.project, "the heartbeat")
		require.NoError(t, err)
		prompt := r.started[0].Prompt
		assert.Contains(t, prompt, "none: start a run for each task that may start, see New tasks.")
		assert.Contains(t, prompt, "\n- New tasks: "+want+". Start or move none that is not critical.\n")
		assert.NotContains(t, prompt, "none: start a run for each task.")
	}
}
