package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/public/views"
)

// The landing page offers the shared demo as a plain form post to /demo (a
// redirect sets the cookie, so no htmx), next to the sign-in links.
func TestHomePage_HasTheTryTheDemoButton(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, views.HomePage().Render(context.Background(), &b))
	out := b.String()
	assert.Contains(t, out, `<form method="post" action="/demo" hx-boost="false"`)
	assert.Contains(t, out, "Try the demo")
	assert.Contains(t, out, `type="submit"`)
	assert.Contains(t, out, "t-btn", "it is a components.Button")
	assert.Contains(t, out, "resets every hour")
	// The owner's words: the broad promise, no single feature in the centre.
	assert.Contains(t, out, "AI-powered operating system for solo developers. Transform stalled ideas into living, revenue-generating products.")
	assert.NotContains(t, out, "task tracker")
	assert.Equal(t, 1, strings.Count(out, `href="/login"`), "one way to sign in, not two buttons to the same page")
}
