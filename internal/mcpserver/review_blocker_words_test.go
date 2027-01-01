package mcpserver_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What review_task says of its fields: a rare harm or regression is a point after the first review.
func TestReviewTask_SaysThatARareRegressionIsABlocker(t *testing.T) {
	said, err := os.ReadFile("testdata/tools/review_task.txt")
	require.NoError(t, err)
	assert.Contains(t, string(said), "is a blocker at any likelihood and goes in points")
	// The first review too: a rare harm or regression is no follow-up.
	assert.Contains(t, string(said), "one with either is a point in every review, never here")
	assert.Contains(t, string(said), "at any likelihood when it has a harm or a Regression: label")
	assert.Contains(t, string(said), "is severity blocker at any likelihood, never a follow-up")
}
