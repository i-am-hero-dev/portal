package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A back that waits for its earlier message is no fault: nothing is written on the task and the
// next look, a minute later, tries again.
func TestHandBacks_HeldByItsEarlierMessage(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.give = func(context.Context, *orchestrator.HandOut) error {
		return orchestrator.ErrPending.Wrap(errStore)
	}
	r.sees("one")
	r.sees()
	next := r.look()
	assert.Equal(t, 1, r.went, "it holds no run")
	assert.Equal(t, time.Minute, next.At.Sub(r.now))
	assert.Empty(t, r.said, "no comment")
}
