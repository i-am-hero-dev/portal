package provider

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
