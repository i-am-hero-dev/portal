package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every reviewer of a runner is told that a rare harm or regression is a point after the
// first review, and how a findings collector is told apart.
func TestRunnerPrompts_ARareRegressionIsABlocker(t *testing.T) {
	assert.Contains(t, shouldIs, `are blockers at any likelihood: give each as a finding of that severity, never as a follow-up`)
	assert.Contains(t, shouldIs, `get_task: collects_findings true`)
	// Collecting changes where a follow-up is kept, not what sends the first review back.
	assert.Contains(t, shouldIs, `in the first review a should that is likely now, and one with a harm or a "Regression:", still sends it back`)
	assert.Contains(t, shouldIs, `put the steps that reproduce each into its text, within 500 characters`)
}
