package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMCPCaller(t *testing.T) {
	assert.Equal(t, "tok#7-100-5", MCPCaller("tok#7-100-5"))
	for _, id := range []string{"", "tok", "tok#", "#7-100-5", "tok#7-100", "tok#laptop", "tok#7-100-5-6"} {
		assert.Empty(t, MCPCaller(id), id)
	}
}

func TestSession_MadeBy(t *testing.T) {
	s := &Session{MCPCallers: []string{"tok#7-90-5", "tok#7-100-5"}}
	assert.True(t, s.MadeBy("tok#7-100-5"))
	assert.False(t, s.MadeBy("tok#7-100-6"), "the pid again, in a later process")
	assert.False(t, s.MadeBy("other#7-100-5"), "the same name with another token")
	assert.False(t, (&Session{}).MadeBy(""), "two that did not say are not the same")
}

func TestSession_Holds(t *testing.T) {
	s := &Session{SessionID: "s1", MCPCallers: []string{"tok#7-90-1", "tok#7-100-5"}}
	for claim, want := range map[string]bool{
		"tok#s1":      true,  // a client that names its session by the id
		"tok#7-100-5": true,  // Claude Code
		"tok#7-90-1":  true,  // the process it ran in before it was resumed
		"tok#7-100":   true,  // claimed before the plugin update
		"tok#7-100-6": false, // a later process with the same pid
		"tok#7-200-5": false,
		"new#7-100-5": false,
		"tok":         false,
		"":            false,
	} {
		assert.Equal(t, want, s.Holds(claim), claim)
	}
	assert.False(t, (&Session{SessionID: "s1"}).Holds("tok#7-100"), "an older plugin: cannot tell")
	assert.False(t, (&Session{}).Holds("tok#"))
}
