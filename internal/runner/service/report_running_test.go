package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// The agent started when preparing ended: heartbeats after that do not move the time.
func TestReport_RunningAtIsTheStart(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	n.report(1, model.RunPreparing, "")
	assert.Nil(t, n.stored().RunningAt)
	n.report(2, model.RunRunning, "")
	first := n.stored().RunningAt
	require.NotNil(t, first)
	n.report(3, model.RunRunning, "")
	assert.Equal(t, first, n.stored().RunningAt)
}
