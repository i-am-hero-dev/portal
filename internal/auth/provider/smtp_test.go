package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/outcall"
)

// HERO-342: CR/LF in the subject or from-name must not start a new header.
func TestSMTPSender_BuildMessage_NoHeaderInjection(t *testing.T) {
	s := &SMTPSender{from: "noreply@example.test", fromName: "App\r\nBcc: x@evil.test"}
	msg := string(s.buildMessage("a@example.test", "Reminder\r\nBcc: y@evil.test", "<p>hi</p>"))

	head, _, _ := strings.Cut(msg, "\r\n\r\n")
	for _, line := range strings.Split(head, "\r\n") {
		assert.False(t, strings.HasPrefix(line, "Bcc:"), line)
	}
	assert.Equal(t, 5, len(strings.Split(head, "\r\n")), head)
}

// The outbound line of a send names the host and the error kind; the
// recipient address (and the SMTP error text that may quote it) never appears.
func TestSMTPSender_Send_LogLineHasNoRecipient(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	outcall.SetDefaultLogger(zap.New(core))
	t.Cleanup(func() { outcall.SetDefaultLogger(zap.NewNop()) })

	// Port 1 refuses the connection, so Send fails fast without a mail server.
	s := &SMTPSender{host: "127.0.0.1", port: 1, from: "noreply@example.test"}
	err := s.Send(context.Background(), "alice@example.com", "Hi", "body")
	require.Error(t, err)

	require.Equal(t, 1, logs.Len())
	m := logs.All()[0].ContextMap()
	assert.Equal(t, "smtp", m["target"])
	assert.NotEmpty(t, m["error_kind"])
	for k, v := range m {
		assert.NotContains(t, fmt.Sprint(v), "alice", k)
	}
}
