package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_FeedbackAdminEmailsCommaList(t *testing.T) {
	t.Setenv("FEEDBACK_ADMIN_EMAILS", "a@example.com, b@example.com,")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, cfg.Feedback.AdminEmails())
}

// The list comes out normalised once, so every consumer (admin gate,
// feedback developers, signup notice, rate migration) sees the same addresses.
func TestLoad_FeedbackAdminEmailsAreLowerCased(t *testing.T) {
	t.Setenv("FEEDBACK_ADMIN_EMAILS", " Owner@Example.COM , ,B@x.io")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, []string{"owner@example.com", "b@x.io"}, cfg.Feedback.AdminEmails())
}
