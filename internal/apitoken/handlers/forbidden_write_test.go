package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestTokenForbiddenWrite_NormalisedPaths: a token may not DELETE a whole task
// or project, however the path is spelled (HERO-360).
func TestTokenForbiddenWrite_NormalisedPaths(t *testing.T) {
	for _, p := range []string{
		"/api/v1/tasks/abc", "/API/V1/Tasks/abc/", "/api/v1//tasks/abc", "/api/v1/./tasks/abc",
		"/api/v1/x/../tasks/abc", "//api/projects/abc", "/api/projects/abc/",
	} {
		assert.Truef(t, tokenForbiddenWrite("DELETE", p), "%q must be forbidden", p)
	}
	assert.False(t, tokenForbiddenWrite("DELETE", "/api/v1/tasks/abc/comments"))
	assert.False(t, tokenForbiddenWrite("POST", "/api/v1/tasks/abc"))
}
