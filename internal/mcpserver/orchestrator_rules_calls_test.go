package mcpserver

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var getTaskCall = regexp.MustCompile("get_task (\\{[^`]*\\})")

// A run copies the calls its rules show, so each has to be one that get_task takes.
func TestOrchestratorRules_GetTaskCallsAreValid(t *testing.T) {
	rules, err := os.ReadFile("../orchestrator/service/rules.md")
	require.NoError(t, err)
	calls := getTaskCall.FindAllStringSubmatch(string(rules), -1)
	require.NotEmpty(t, calls)
	for _, call := range calls {
		var in GetTaskIn
		dec := json.NewDecoder(bytes.NewBufferString(call[1]))
		dec.DisallowUnknownFields()
		require.NoError(t, dec.Decode(&in), call[1])
		assert.NotEmpty(t, in.TaskKey, call[1])
		assert.NoError(t, checkView(&in), call[1])
		_, err = commentsLimit(in.CommentsLimit)
		assert.NoError(t, err, call[1])
		_, err = in.pick(nil)
		assert.NoError(t, err, call[1])
	}
}
