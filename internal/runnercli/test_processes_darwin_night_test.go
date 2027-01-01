//go:build night && darwin

package runnercli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A look that was stopped says so: an empty list would mean that nothing is left.
func TestTestProcesses_AStoppedLookIsAnError(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := newAttempt(t).procs.look(ctx)
	assert.ErrorIs(t, err, context.Canceled)
}
