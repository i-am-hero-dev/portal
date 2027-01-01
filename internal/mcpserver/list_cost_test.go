package mcpserver

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The SDK does not know the output schemas, so nothing else would notice a
// tool that lost its own.
func TestToolList_EveryToolHasAnOutputSchema(t *testing.T) {
	var out struct {
		Result struct {
			Tools []struct {
				Name         string         `json:"name"`
				OutputSchema map[string]any `json:"outputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(post(t, fullServer(t), listTools)), &out))
	require.NotEmpty(t, out.Result.Tools)
	for _, tool := range out.Result.Tools {
		assert.Equal(t, "object", tool.OutputSchema["type"], tool.Name)
	}
}
