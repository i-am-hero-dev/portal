package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wireClient serves send_session_message through the real MCP SDK over an
// in-memory transport, so the test sees what a client gets on the wire. The
// tenant and actor that the HTTP middleware would set are put in by the
// wrapper.
func wireClient(t *testing.T, s *Server) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	addTool(srv, &mcp.Tool{Name: "send_session_message"}, func(_ context.Context, req *mcp.CallToolRequest, in SendSessionMessageIn) (*mcp.CallToolResult, SendSessionMessageOut, error) {
		return s.sendSessionMessage(ctxOf("tok"), req, in)
	})
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func wireSend(t *testing.T, cs *mcp.ClientSession, to, from string) (res *mcp.CallToolResult, out map[string]any) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "send_session_message", Arguments: map[string]any{"session_id": to, "from_session_id": from, "text": "x"},
	})
	require.NoError(t, err)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &out))
	return res, out
}

// The 21st message from one sender in a minute and the 61st to one receiver
// in an hour come back to the client as an error result with code 429 and a
// wait, and nothing is queued for them.
func TestSendSessionMessage_Wire429(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &fromMessenger{}
	cs := wireClient(t, limitedServer(m, func() time.Time { return now }))

	for i := 0; i < 20; i++ {
		res, _ := wireSend(t, cs, fmt.Sprintf("r%d", i), "me")
		require.False(t, res.IsError, "message %d", i+1)
	}
	res, out := wireSend(t, cs, "r99", "me")
	assert.True(t, res.IsError, "21st from one sender")
	assert.Equal(t, "rate_limited", out["error"])
	assert.EqualValues(t, 429, out["code"])
	assert.EqualValues(t, 60, out["retry_after_seconds"])
	assert.Contains(t, res.Content[0].(*mcp.TextContent).Text, "429 rate_limited: this session sent 20 messages")
	assert.Equal(t, 20, m.queued)

	// Fill receiver "full" with 60 messages from different senders over the hour.
	for i := 0; i < 60; i++ {
		now = now.Add(30 * time.Second)
		r, _ := wireSend(t, cs, "full", fmt.Sprintf("s%d", i))
		require.False(t, r.IsError, "to full %d", i+1)
	}
	res, out = wireSend(t, cs, "full", "s-new")
	assert.True(t, res.IsError, "61st to one receiver")
	assert.EqualValues(t, 429, out["code"])
	assert.Positive(t, out["retry_after_seconds"])
	assert.Contains(t, res.Content[0].(*mcp.TextContent).Text, "session full received 60 messages in the last hour")
	assert.Equal(t, 80, m.queued, "refused messages queue nothing")
}
