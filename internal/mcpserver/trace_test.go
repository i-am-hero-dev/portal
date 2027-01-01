package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/fiberzap"
)

// A tool call passes the MCP library between the request and the tool: its
// own line must still have the trace_id of the request that brought it.
func TestToolCall_LineCarriesTheRequestsTrace(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	log := zap.New(core)
	cfg := quietConfig(t)
	cfg.Logger = log
	s, err := New(cfg)
	require.NoError(t, err)
	app := fiber.New()
	app.Use(fiberzap.New(log, nil))
	s.RegisterRoutes(app)

	req := httptest.NewRequest(http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"guide","arguments":{}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	id := resp.Header.Get("X-Trace-Id")
	require.Len(t, id, 32)
	require.Equal(t, 1, logs.FilterMessage("mcp tool call").Len())
	for _, e := range logs.All() {
		assert.Equal(t, id, e.ContextMap()["trace_id"], e.Message)
	}
}
