package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/handlers"
	taskmodel "iamhero.dev/internal/task/model"
)

// The runner hears with the run which branches of its task GitHub merged.
func TestLease_NamesTheMergedBranches(t *testing.T) {
	states := map[string]string{}
	runSetup = append(runSetup, func(h *handlers.Handler) { h.SetTaskPRStates(prStates(t, states)) })
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")

	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})
	states[task.ID.Hex()] = "merged"
	e.startTest(t, task)
	code, run := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, mergedOne, run.Merged)
}
