package live

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A room is a project key or a task key; every generated shape is a room
// name, anything else is not put into an event name.
func TestValidRoomName_EveryGeneratedShape(t *testing.T) {
	for _, n := range []string{"A", "HERO", "ABCDEFGHIJ12", "A-1", "ABCDEFGHIJ12-5"} {
		assert.True(t, validRoomName(n), n)
	}
	for _, n := range []string{"", "hero", "HERO-", "HERO 1", "ABCDEFGHIJK"} {
		assert.False(t, validRoomName(n), n)
	}
}
