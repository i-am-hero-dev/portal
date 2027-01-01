package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseHook_Process(t *testing.T) {
	parse := func(process string) *Process {
		var body map[string]any
		require.NoError(t, json.Unmarshal([]byte(`{"session_id":"s1","_iamhero":{"process":`+process+`}}`), &body))
		h, err := ParseHook(body)
		require.NoError(t, err)
		return h.Process
	}
	assert.Equal(t, &Process{PID: 40, TTY: "ttys011", App: "acmeterm", Parent: "herdr-core", Herdr: "t7"},
		parse(`{"pid":40,"tty":"ttys011","app":"acmeterm","parent":"herdr-core","herdr":"t7"}`))
	assert.Equal(t, &Process{PID: 40, Parent: "a b"}, parse(`{"pid":40,"parent":"a\u202e\nb","herdr":"t7; rm x"}`))
	for _, none := range []string{`null`, `"x"`, `{}`, `{"pid":0}`, `{"pid":"40"}`, `{"pid":1e300}`} {
		assert.Nil(t, parse(none), none)
	}
}

func TestProcess_StartedBy(t *testing.T) {
	for parent, want := range map[string]string{"zsh": "", "bash": "", "login": "", "": "", "herdr-core": "herdr-core"} {
		assert.Equal(t, want, (&Process{PID: 1, Parent: parent}).StartedBy(), parent)
	}
	assert.Empty(t, (*Process)(nil).StartedBy(), "the hook did not say")
}
