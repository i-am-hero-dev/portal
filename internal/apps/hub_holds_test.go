package apps

import (
	"testing"

	"github.com/stretchr/testify/assert"

	tasksvc "iamhero.dev/internal/task/service"
)

// A back that is marked late ends the hold it began only when the hub listens.
func TestHoldTopics_AMarkedReview(t *testing.T) {
	assert.Contains(t, holdTopics, tasksvc.ReviewMarked)
}
