package actor_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
)

func TestHolds(t *testing.T) {
	for name, tc := range map[string]struct {
		caller, heldBy string
		want           bool
	}{
		"the same name":                     {"tok#7-100-5", "tok#7-100-5", true},
		"the plugin updated in between":     {"tok#7-100-5", "tok#7-100", true},
		"a caller without the mark":         {"tok#7-100", "tok#7-100-5", false},
		"another process with the pid":      {"tok#7-100-6", "tok#7-100-5", false},
		"another pid":                       {"tok#7-101-5", "tok#7-100", false},
		"a longer pid":                      {"tok#7-1001-5", "tok#7-100", false},
		"another host":                      {"tok#8-100-5", "tok#7-100", false},
		"another token":                     {"new#7-100-5", "tok#7-100", false},
		"the token without a session":       {"tok#7-100-5", "tok", false},
		"a name of another client":          {"tok#my-app-1", "tok#my-app", false},
		"a client that names no session":    {"tok", "tok", true},
		"an older plugin, before and after": {"tok#7-100", "tok#7-100", true},
	} {
		assert.Equal(t, tc.want, actor.Holds(tc.caller, tc.heldBy), name)
	}
}

func TestMayHold(t *testing.T) {
	for name, tc := range map[string]struct {
		caller, heldBy string
		want           bool
	}{
		"what Holds says":                        {"tok#7-100-5", "tok#7-100", true},
		"no name, held under a session id":       {"tok", "tok#codex-0199-ab", true},
		"a uuid":                                 {"tok", "tok#11111111-2222-4333-8444-555555555555", true},
		"no name, held by a claude process":      {"tok", "tok#7-100-5", false},
		"no name, held by an older plugin":       {"tok", "tok#7-100", false},
		"another token":                          {"new", "tok#codex-0199-ab", false},
		"another session id":                     {"tok#codex-b", "tok#codex-a", false},
		"a session, held by the token's no name": {"tok#codex-a", "tok", false},
	} {
		assert.Equal(t, tc.want, actor.MayHold(tc.caller, tc.heldBy), name)
	}
}
