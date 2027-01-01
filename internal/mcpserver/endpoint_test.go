package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// endpoint is POST /mcp as an agent's client calls it.
type endpoint struct{ app *fiber.App }

// post sends one JSON-RPC request and reads the answer into out.
func (e *endpoint) post(t *testing.T, method string, params, out any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, out), string(raw))
}

// call runs one tools/call and returns the result text and whether the
// tool reported an error.
func (e *endpoint) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Structured json.RawMessage `json:"structuredContent"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	e.post(t, "tools/call", map[string]any{"name": tool, "arguments": args}, &out)
	if out.Error != nil {
		return out.Error.Message, true
	}
	require.NotEmpty(t, out.Result.Content)
	if !out.Result.IsError {
		e.requireListedSchema(t, tool, out.Result.Structured)
	}
	return out.Result.Content[0].Text, out.Result.IsError
}

// toolSchemas are the output schemas by tool name, as tools/list gives them.
var toolSchemas sync.Map // string -> *jsonschema.Resolved

// requireListedSchema checks an answer against the schema a client gets for the
// tool. The server does not check its own answers, a client may.
func (e *endpoint) requireListedSchema(t *testing.T, tool string, answer json.RawMessage) {
	t.Helper()
	if _, ok := toolSchemas.Load(tool); !ok {
		e.listSchemas(t)
	}
	v, ok := toolSchemas.Load(tool)
	require.True(t, ok, "tools/list has no output schema for %s", tool)
	schema, ok := v.(*jsonschema.Resolved)
	require.True(t, ok)
	var got any
	require.NoError(t, json.Unmarshal(answer, &got), string(answer))
	require.NoError(t, schema.Validate(got), "%s answers with something its schema does not allow", tool)
}

func (e *endpoint) listSchemas(t *testing.T) {
	t.Helper()
	var out struct {
		Result struct {
			Tools []struct {
				Name         string             `json:"name"`
				OutputSchema *jsonschema.Schema `json:"outputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	e.post(t, "tools/list", map[string]any{}, &out)
	for _, tool := range out.Result.Tools {
		if tool.OutputSchema == nil {
			continue
		}
		resolved, err := tool.OutputSchema.Resolve(nil)
		require.NoError(t, err, tool.Name)
		toolSchemas.Store(tool.Name, resolved)
	}
}
