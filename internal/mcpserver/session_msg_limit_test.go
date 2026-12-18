package mcpserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// fromMessenger also answers session-to-session sends and counts what was
// queued, so a test can prove a refused message queued nothing.
type fromMessenger struct {
	findMessenger
	queued int
}

func (f *fromMessenger) SendToSession(ctx context.Context, sid, text, by string) (*agentmsg.Message, error) {
	f.queued++
	return f.findMessenger.SendToSession(ctx, sid, text, by)
}

func (f *fromMessenger) SendFromSession(ctx context.Context, to, _, text string) (*agentmsg.Message, error) {
	return f.SendToSession(ctx, to, text, "")
}

func limitedServer(m *fromMessenger, now func() time.Time) *Server {
	s := findServer(&m.findMessenger)
	s.cfg.SessionMessages = m
	s.cfg.Logger = zap.NewNop()
	return s.WithSendLimiter(entitlements.NewMemoryRateLimiter(now))
}

func ctxOf(token string) context.Context {
	ctx := tenant.Set(context.Background(), "t1")
	return actor.Set(ctx, actor.Actor{ID: token, Type: actor.TypeAgent})
}

// send calls the tool and returns a refusal by a budget (an IsError result
// with code 429) as a sendLimitedError, other failures as they are.
func send(ctx context.Context, s *Server, to, from string) error {
	res, out, err := s.sendSessionMessage(ctx, nil, SendSessionMessageIn{SessionID: to, FromSessionID: from, Text: "x"})
	if err != nil {
		return err
	}
	if res != nil && res.IsError {
		if out.Code != 429 || out.Error != "rate_limited" || out.RetryAfterSeconds < 1 || out.Status != "rate_limited" {
			return fmt.Errorf("refusal without the 429 fields: %+v", out)
		}
		return sendLimitedError{msg: res.Content[0].(*mcp.TextContent).Text, wait: out.RetryAfterSeconds}
	}
	return nil
}

func TestSendSessionMessage_PerSenderLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &fromMessenger{}
	s := limitedServer(m, func() time.Time { return now })
	ctx := ctxOf("tok")
	// Spread over receivers so only the sender budget can trip.
	for i := 0; i < 20; i++ {
		require.NoError(t, send(ctx, s, fmt.Sprintf("r%d", i), "me"), "message %d", i+1)
	}
	now = now.Add(15 * time.Second)
	err := send(ctx, s, "r99", "me")
	require.Error(t, err)
	var limited sendLimitedError
	assert.ErrorAs(t, err, &limited)
	assert.Contains(t, err.Error(), "this session sent 20 messages in the last minute; wait 45 s")
	assert.Equal(t, 20, m.queued, "a refused message queues nothing")

	// Another session behind the same token has its own budget.
	require.NoError(t, send(ctx, s, "r99", "other"))
	// The window passes: the sender may send again.
	now = now.Add(46 * time.Second)
	require.NoError(t, send(ctx, s, "r99", "me"))
}

func TestSendSessionMessage_NoFromSessionCountsPerToken(t *testing.T) {
	m := &fromMessenger{}
	s := limitedServer(m, nil)
	for i := 0; i < 20; i++ {
		require.NoError(t, send(ctxOf("tok"), s, fmt.Sprintf("r%d", i), ""))
	}
	err := send(ctxOf("tok"), s, "r99", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "this token sent 20 messages")
	require.NoError(t, send(ctxOf("tok2"), s, "r99", ""), "another token is not affected")
}

func TestSendSessionMessage_PerReceiverLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &fromMessenger{}
	s := limitedServer(m, func() time.Time { return now })
	// 60 messages in an hour to one session from many senders (3 per minute each).
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		require.NoError(t, send(ctxOf("tok"), s, "target", fmt.Sprintf("sender%d", i)), "message %d", i+1)
	}
	err := send(ctxOf("tok"), s, "target", "sender-new")
	require.Error(t, err)
	var limited sendLimitedError
	assert.ErrorAs(t, err, &limited)
	assert.Contains(t, err.Error(), "session target received 60 messages in the last hour; wait ")
	assert.Equal(t, 60, m.queued)
	require.NoError(t, send(ctxOf("tok"), s, "elsewhere", "sender-new"), "other receivers are not affected")
}

func TestSendSessionMessage_NoLimiterNoLimit(t *testing.T) {
	m := &fromMessenger{}
	s := findServer(&m.findMessenger)
	s.cfg.SessionMessages = m
	for i := 0; i < 100; i++ {
		require.NoError(t, send(ctxOf("tok"), s, "r", "me"))
	}
}
