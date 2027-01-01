package mcpserver_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
)

// A refused receiver must not eat the sender's per-minute budget: the sender
// keeps all 20 messages for other sessions.
func TestSendSessionMessage_ReceiverRefusalRefundsSender(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &sentBox{}
	s := limitedServer(t, m, func() time.Time { return now })
	// Fill the receiver's hour with 60 messages from other senders.
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, "full", fmt.Sprintf("s%d", i)))
	}
	for i := 0; i < 20; i++ {
		require.Error(t, send(mcpserver.CtxOf("tok"), s, "full", "me"), "refused %d", i+1)
	}
	for i := 0; i < 20; i++ {
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, fmt.Sprintf("r%d", i), "me"), "message %d", i+1)
	}
	assert.Equal(t, 80, len(m.to))
}

// A failed write queues nothing, so neither budget may be used up by it.
func TestSendSessionMessage_FailedWriteRefundsBoth(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &sentBox{fail: errors.New("insert failed")}
	s := limitedServer(t, m, func() time.Time { return now })
	for i := 0; i < 70; i++ {
		err := send(mcpserver.CtxOf("tok"), s, "target", "me")
		require.Error(t, err)
		var limited mcpserver.SendLimited
		require.False(t, errors.As(err, &limited), "attempt %d hit a limit: %v", i+1, err)
	}
	m.fail = nil
	for i := 0; i < 20; i++ {
		require.NoError(t, send(mcpserver.CtxOf("tok"), s, "target", "me"), "message %d", i+1)
	}
	assert.Equal(t, 20, len(m.to))
}
