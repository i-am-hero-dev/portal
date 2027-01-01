package runnercli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fakeMCP is the hub's MCP with the two tools that a reviewer calls; called gets the
// tool, the task and the verdict_code of each call and says whether it is refused.
func fakeMCP(t *testing.T, token string, called func(string) (refused bool)) http.HandlerFunc {
	t.Helper()
	tool := func(name string) any {
		return map[string]any{"name": name, "description": name, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"task_key": map[string]string{"type": "string"}, "verdict_code": map[string]string{"type": "string"}}}}
	}
	return func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Authorization") != "Bearer "+token {
			t.Error("MCP request without the run's token")
		}
		if q.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ProtocolVersion, Name string
				Arguments             map[string]string
			}
		}
		assert.NoError(t, json.NewDecoder(q.Body).Decode(&in))
		var out any
		switch in.Method {
		case "initialize":
			out = map[string]any{"protocolVersion": in.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "iamhero", "version": "1"}}
		case "tools/list":
			out = map[string]any{"tools": []any{tool("get_task"), tool("review_task")}}
		case "tools/call":
			refused := called(strings.TrimSpace(in.Params.Name + " " + in.Params.Arguments["task_key"] + " " + in.Params.Arguments["verdict_code"]))
			out = map[string]any{"isError": refused, "content": []any{map[string]string{"type": "text", "text": "answered"}}}
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": out}))
	}
}
