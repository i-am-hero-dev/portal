package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// IsClosed (Go checks) and ClosedStatuses (Mongo filters) read one list, so
// they cannot disagree: every closed status is closed, every other is open,
// and a caller cannot change the list through the returned slice.
func TestClosedStatuses_AgreeWithIsClosed(t *testing.T) {
	closed := ClosedStatuses()
	assert.ElementsMatch(t, []string{StatusDone, StatusCancelled}, closed)
	for _, s := range closed {
		assert.True(t, IsClosed(s), s)
	}
	for _, s := range []string{StatusTodo, StatusInProgress, StatusReview, StatusSomeday, "", "unknown"} {
		assert.False(t, IsClosed(s), s)
	}
	closed[0] = "mutated"
	assert.True(t, IsClosed(StatusDone), "the list is a copy")
}
