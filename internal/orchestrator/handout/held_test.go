package handout_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A held message keeps the assignment: nothing is taken back and nothing is sent.
func TestHands_Give_AHeldMessageKeepsTheAssignment(t *testing.T) {
	r := newRig(t)
	r.records()
	o := r.work()
	o.After = func(context.Context, *taskmodel.Task) error { return orchestrator.ErrHeld }
	require.ErrorIs(t, r.hands.Give(r.ctx, o), orchestrator.ErrHeld)
	assert.NotNil(t, r.task.Assignment)
}
