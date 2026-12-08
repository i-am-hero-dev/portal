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
