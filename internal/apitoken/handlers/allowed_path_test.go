package handlers_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/apitoken/handlers"
)

// A token may call only whole path segments under its prefixes; sibling
// routes that merely start with the same letters stay session-only.
func TestTokenAllowedPath_MatchesSegments(t *testing.T) {
	for _, p := range []string{"/api/v1/tasks", "/api/v1", "/api/projects", "/api/projects/HERO", "/mcp", "/mcp/"} {
		assert.True(t, handlers.TokenAllowedPath(p), p)
	}
	for _, p := range []string{"/api/v10/x", "/api/projectsX", "/api/projects-admin", "/mcpfoo", "/api/v1x", "/settings/tokens", "/tasks/6b2429bb9ece33d33aa6803c/tier", "/projects/6b2429bb9ece33d33aa6803c/tiers/gates/on", "/"} {
		assert.False(t, handlers.TokenAllowedPath(p), p)
	}
}
