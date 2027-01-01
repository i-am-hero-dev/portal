package mcpserver_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// A critical text to settle is said before any other reason not to start or review.
func TestMCP_CriticalTextGoesBeforeOtherRefusals(t *testing.T) {
	settle := &orchestrator.CriticalStep{TaskKey: "WORK-9", Step: orchestrator.CriticalSettle}
	start := map[string]any{"task_key": "WORK-1"}
	review := map[string]any{"task_key": "WORK-1", "sha": handSHA, "reviewer": "Codex"}
	for name, c := range map[string]struct {
		tool  string
		args  map[string]any
		other competing
		limit error
	}{
		"the limit of open work": {tool: "start_run", args: start, limit: errx.Conflict("0 sessions: the limit is 0")},
		"a full executor":        {tool: "start_run", args: start, other: competing{executor: errx.Conflict("every slot is taken")}},
		"no reviewer is ready":   {tool: "start_review", args: review, other: competing{ready: errx.Conflict("its tests are still running")}},
		"a text by a reader":     {tool: "start_review", args: map[string]any{"task_key": "WORK-1", "kind": "task", "reviewer": "Codex", "session_id": "nobody"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, who := criticalRigRefusing(t, c.other)
			h.work.Priority = taskmodel.PriorityHigh
			if c.limit != nil {
				who.ExpectedCalls = slices.DeleteFunc(who.ExpectedCalls, func(call *mock.Call) bool { return call.Method == "MayStartNew" })
				who.EXPECT().MayStartNew(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task) error { return c.limit }).Maybe()
			}
			who.EXPECT().CriticalStep(mock.Anything, h.project.ID).Return(settle, nil)

			for range 2 { // a retry says the same
				refusal := h.refused(c.tool, c.args)
				assert.Contains(t, refusal, "of the critical task WORK-9")
				assert.Contains(t, refusal, "the owner has to list one")
			}
		})
	}
}
