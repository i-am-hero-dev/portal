package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// The close gate of the tiers is the task service's; an agent that closes against it gets
// the reason, and the task stays where it is.
func TestMCP_UpdateShowsWhatHoldsTheClose(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusReview
	r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, errx.Conflict("tier contract: a person closes it")).Once()
	text := r.serve().refused("update_task", map[string]any{"task_key": "WORK-1", "status": "done"})
	assert.Contains(t, text, "contract")
}
