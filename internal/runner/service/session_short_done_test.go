package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A long end of a request is cut in the journal, and a cut one would not say how it ended.
func TestShortDone(t *testing.T) {
	raw, err := json.Marshal(agent.Event{Seq: 3, Kind: agent.EventApprovalDone, Approval: &agent.Approval{
		ID: "a", Tool: "Write", Outcome: "cancelled", Input: []byte(`"` + strings.Repeat("x", 500) + `"`),
	}})
	require.NoError(t, err)
	var got agent.Event
	require.NoError(t, json.Unmarshal([]byte(shortDone(raw, string(raw[:200]))), &got))
	assert.Equal(t, &agent.Approval{ID: "a", Tool: "Write", Outcome: "cancelled"}, got.Approval)
	assert.Equal(t, "cut", shortDone([]byte("not an event"), "cut"))
}
