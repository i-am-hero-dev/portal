package mcpserver_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/mcpserver"
)

// limitedServer is findServer with the send budgets on the clock now.
func limitedServer(t *testing.T, m *sentBox, now func() time.Time) *mcpserver.Server {
	return findServer(t, m, openRows()).WithSendLimiter(entitlements.NewMemoryRateLimiter(now))
}

// send calls the tool and returns a refusal by a budget (an IsError result
// with code 429) as a mcpserver.SendLimited, other failures as they are.
func send(ctx context.Context, s *mcpserver.Server, to, from string) error {
	res, out, err := mcpserver.SendSessionMessage(s, ctx, nil, mcpserver.SendSessionMessageIn{SessionID: to, FromSessionID: from, Text: "x"})
	if err != nil {
		return err
	}
	if res != nil && res.IsError {
		if out.Code != 429 || out.Error != "rate_limited" || out.RetryAfterSeconds < 1 || out.Status != "rate_limited" {
			return fmt.Errorf("refusal without the 429 fields: %+v", out)
		}
		return mcpserver.NewSendLimited(res.Content[0].(*mcp.TextContent).Text, out.RetryAfterSeconds)
	}
	return nil
}

func TestSendSessionMessage_PerSenderLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &sentBox{}
	s := limitedServer(t, m, func() time.Time { return now })
	ctx := mcpserver.CtxOf("tok")
	// Spread over receivers so only the sender budget can trip.
	for i := 0; i < 20; i++ {
		require.NoError(t, send(ctx, s, fmt.Sprintf("r%d", i), "me"), "message %d", i+1)
	}
	now = now.Add(15 * time.Second)
	err := send(ctx, s, "r99", "me")
	require.Error(t, err)
	var limited mcpserver.SendLimited
	assert.ErrorAs(t, err, &limited)
	assert.Contains(t, err.Error(), "this session sent 20 messages in the last minute; wait 45 s")
	assert.Equal(t, 20, len(m.to), "a refused message queues nothing")

	// Another session behind the same token has its own budget.
	require.NoError(t, send(ctx, s, "r99", "other"))
	// The window passes: the sender may send again.
	now = now.Add(46 * time.Second)
	require.NoError(t, send(ctx, s, "r99", "me"))
}

func TestSendSessionMessage_NoFromSessionCountsPerToken(t *testing.T) {
	m := &sentBox{}
	s := limitedServer(t, m, nil)
	for i := 0; i < 20; i++ {
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, fmt.Sprintf("r%d", i), ""))
	}
	err := send(mcpserver.CtxOf("tok"), s, "r99", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "this token sent 20 messages")
	require.NoError(t, send(mcpserver.CtxOf("tok2"), s, "r99", ""), "another token is not affected")
}

func TestSendSessionMessage_PerReceiverLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &sentBox{}
	s := limitedServer(t, m, func() time.Time { return now })
	// 60 messages in an hour to one session from many senders (3 per minute each).
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, "target", fmt.Sprintf("sender%d", i)), "message %d", i+1)
	}
	err := send(mcpserver.CtxOf("tok"), s, "target", "sender-new")
	require.Error(t, err)
	var limited mcpserver.SendLimited
	assert.ErrorAs(t, err, &limited)
	assert.Contains(t, err.Error(), "session target received 60 messages in the last hour; wait ")
	assert.Equal(t, 60, len(m.to))
	require.NoError(t, send(mcpserver.CtxOf("tok"), s, "elsewhere", "sender-new"), "other receivers are not affected")
}

func TestSendSessionMessage_NoLimiterNoLimit(t *testing.T) {
	m := &sentBox{}
	s := findServer(t, m, openRows())
	for i := 0; i < 100; i++ {
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, "r", "me"))
	}
}

func TestSendSessionMessage_BudgetIsThePersons(t *testing.T) {
	m := &sentBox{}
	s := limitedServer(t, m, nil)
	for i := range 20 {
		require.NoError(t, send(mcpserver.InTenant("alice", "alice", "k1"), s, fmt.Sprintf("r%d", i), "s1"))
	}
	require.Error(t, send(mcpserver.InTenant("shared", "alice", "k2"), s, "r99", "s1"), "another tenant gives no new budget")
	require.NoError(t, send(mcpserver.InTenant("shared", "bob", "k3"), s, "r99", "s1"), "another member has their own")
}
