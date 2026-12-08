//go:build integration

package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// get_task returns agent_activity only once a hooked session is bound to
// the task, with the MCP prefix cut off the tool name.
func TestMCP_GetTaskAgentActivity(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)

	text, isErr := f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.NotContains(t, text, "agent_activity", "never claimed by a hooked session")

	id, err := bson.ObjectIDFromHex(f.workID)
	require.NoError(t, err)
	require.NoError(t, f.events.ApplySession(tenant.Set(context.Background(), "u1"), &model.SessionUpdate{
		SessionID: "s1", Machine: "Studio", LastTool: "mcp__iamhero__claim_task", At: utc.Now().Add(-2 * time.Minute),
		Bind: &model.Binding{TaskID: id, TaskKey: f.workKey},
	}))

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"agent_activity"`)
	assert.Contains(t, text, `"state":"active"`)
	assert.Contains(t, text, `"last_tool":"claim_task"`)
	assert.Contains(t, text, `"machine":"Studio"`)
	assert.Contains(t, text, `"sessions":1`)
}
