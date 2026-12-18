package actor_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
)

// One table: every actor type, with and without a name, gets one answer.
func TestDisplayName(t *testing.T) {
	tests := []struct {
		name string
		typ  actor.Type
		nm   string
		id   string
		want string
	}{
		{"user", actor.TypeUser, "", "u1", "you"},
		{"user with a name", actor.TypeUser, "Ann", "u1", "Ann"},
		{"agent with a name", actor.TypeAgent, "planner", "tok1", "planner"},
		{"agent without a name", actor.TypeAgent, "", "tok1", "agent"},
		{"system", actor.TypeSystem, "", "system", "system"},
		{"system with a component id", actor.TypeSystem, "", "cron-reminders", "system"},
		{"no type: owner and MCP agents were stored alike", "", "", "tenant-1", "unknown"},
		{"no type, no id", "", "", "", "unknown"},
		{"unknown type with an id", "robot", "", "r1", "r1"},
		{"unknown type without an id", "robot", "", "", "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, actor.DisplayName(tt.typ, tt.nm, tt.id))
		})
	}
}

// Where a missing type is known to be the owner (old web comments) the
// explicit variant says "you"; a named record still shows its name.
func TestDisplayNameOwnerDefault(t *testing.T) {
	assert.Equal(t, "you", actor.DisplayNameOwnerDefault("", "", "tenant-1"))
	assert.Equal(t, "Ann", actor.DisplayNameOwnerDefault("", "Ann", "tenant-1"))
	assert.Equal(t, "agent", actor.DisplayNameOwnerDefault(actor.TypeAgent, "", "tok1"))
	assert.Equal(t, "system", actor.DisplayNameOwnerDefault(actor.TypeSystem, "", "x"))
}
