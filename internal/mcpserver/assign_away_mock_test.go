package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Whoever assigns, a key without the right to work takes no task.
func TestMCP_AssignTask_ASessionOfAManagerKeyIsRefused(t *testing.T) {
	h := newHandRig(t)
	h.open[0].NoWork, h.open[0].NoReview, h.open[0].KeyRole = true, true, "Project manager"
	h.serve()

	got := h.refused("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"})

	assert.Contains(t, got, "role Project manager")
}
