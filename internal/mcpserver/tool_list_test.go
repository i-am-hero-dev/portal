package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/fiberzap"
)

const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// post sends one JSON-RPC message to the MCP handler as a client does.
func post(tb testing.TB, s *Server, body string) string {
	tb.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	if w.Code >= http.StatusBadRequest {
		tb.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

// The written copy says what the SDK would write from the registered tool,
// and the registered tool, which calls are checked against, is not touched.
func TestWrittenTools_SameJSONAndTheToolIsUntouched(t *testing.T) {
	in, err := jsonschema.For[ClaimIn](nil)
	require.NoError(t, err)
	out, err := jsonschema.For[TaskOut](nil)
	require.NoError(t, err)
	before := []*mcp.Tool{
		{Name: "one", Description: "a < b && c", Annotations: readOnly, InputSchema: in, OutputSchema: out},
		{Name: "no output", InputSchema: map[string]any{"type": "object"}},
	}
	list := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return &mcp.ListToolsResult{Tools: append([]*mcp.Tool{}, before...)}, nil
	}
	want, err := json.Marshal(before)
	require.NoError(t, err)

	w := new(writtenTools)
	for range 2 {
		res, err := w.middleware(list)(context.Background(), "tools/list", nil)
		require.NoError(t, err)
		got, ok := res.(*mcp.ListToolsResult)
		require.True(t, ok)
		raw, err := json.Marshal(got.Tools)
		require.NoError(t, err)
		assert.Equal(t, string(want), string(raw))
		assert.IsType(t, json.RawMessage{}, got.Tools[0].InputSchema)
		assert.Nil(t, got.Tools[1].OutputSchema)
	}
	assert.IsType(t, &jsonschema.Schema{}, before[0].OutputSchema)
}

// Tools are added after New (vaults, contexts), some while clients may
// already ask: the list has them on the next request.
func TestToolList_FollowsToolsAddedLater(t *testing.T) {
	t.Parallel()
	s, err := New(quietConfig(t))
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { assert.NotContains(t, post(t, s, listTools), `"vault_link"`) })
	}
	wg.Wait()
	s.WithVaults(BuildVaults(t))
	assert.Contains(t, post(t, s, listTools), `"vault_link"`)
}

// The access log names the MCP method, and never text a client made up.
func TestRegisterRoutes_LogsTheMethod(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zap.InfoLevel)
	app := fiber.New()
	app.Use(fiberzap.New(zap.New(core), nil))
	fullServer(t).RegisterRoutes(app)
	for body, want := range map[string]string{
		listTools: "tools/list",
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`: "notifications/initialized",
		` [` + listTools + `]`: "batch",
		`{"jsonrpc":"2.0","id":1,"method":"a secret, with spaces"}`:           "other",
		`{"jsonrpc":"2.0","id":1,"method":"` + strings.Repeat("a", 65) + `"}`: "other",
		`not json`: "other",
		``:         "other",
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		got := logs.TakeAll()
		require.Len(t, got, 1)
		assert.Equal(t, want, got[0].ContextMap()["rpc_method"], body)
	}
}

// What each request without a tool call costs, over the full tool set:
// go test -run '^$' -bench RequestsWithoutToolCall -benchmem ./internal/mcpserver/
func BenchmarkRequestsWithoutToolCall(b *testing.B) {
	s := fullServer(b)
	for _, m := range []struct{ name, body string }{
		{"initialize", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"bench","version":"1"}}}`},
		{"initialized", `{"jsonrpc":"2.0","method":"notifications/initialized"}`},
		{"tools_list", listTools},
		{"resources_list", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`},
		{"ping", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
	} {
		b.Run(m.name, func(b *testing.B) {
			n := 0
			for b.Loop() {
				n = len(post(b, s, m.body))
			}
			b.ReportMetric(float64(n), "bytes")
		})
	}
}
