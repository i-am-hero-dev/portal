package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
)

// failingMessenger refuses every write while fail is set, so a test can show
// that a message that was not queued gives its budget back.
type failingMessenger struct {
	fromMessenger
	fail bool
}

func (f *failingMessenger) SendFromSession(ctx context.Context, to, from, text string) (*agentmsg.Message, error) {
	if f.fail {
		return nil, errors.New("insert failed")
	}
	return f.fromMessenger.SendFromSession(ctx, to, from, text)
}

// A refused receiver must not eat the sender's per-minute budget: the sender
// keeps all 20 messages for other sessions.
func TestSendSessionMessage_ReceiverRefusalRefundsSender(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &fromMessenger{}
	s := limitedServer(m, func() time.Time { return now })
	// Fill the receiver's hour with 60 messages from other senders.
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		require.NoError(t, send(ctxOf("tok"), s, "full", fmt.Sprintf("s%d", i)))
	}
	for i := 0; i < 20; i++ {
		require.Error(t, send(ctxOf("tok"), s, "full", "me"), "refused %d", i+1)
	}
	for i := 0; i < 20; i++ {
		require.NoError(t, send(ctxOf("tok"), s, fmt.Sprintf("r%d", i), "me"), "message %d", i+1)
	}
	assert.Equal(t, 80, m.queued)
}

// A failed write queues nothing, so neither budget may be used up by it.
func TestSendSessionMessage_FailedWriteRefundsBoth(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &failingMessenger{fail: true}
	s := limitedServer(&m.fromMessenger, func() time.Time { return now })
	s.cfg.SessionMessages = m
	for i := 0; i < 70; i++ {
		err := send(ctxOf("tok"), s, "target", "me")
		require.Error(t, err)
		var limited sendLimitedError
		require.False(t, errors.As(err, &limited), "attempt %d hit a limit: %v", i+1, err)
	}
	m.fail = false
	for i := 0; i < 20; i++ {
		require.NoError(t, send(ctxOf("tok"), s, "target", "me"), "message %d", i+1)
	}
	assert.Equal(t, 20, m.queued)
}
