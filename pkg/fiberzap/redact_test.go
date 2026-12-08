package fiberzap

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRedactPath_HidesOneTimeTokens(t *testing.T) {
	assert.Equal(t, "/downloads/…", RedactPath("/downloads/ABCDEF123"))
	assert.Equal(t, "/uploads/…", RedactPath("/uploads/XYZ"))
	assert.Equal(t, "/uploads/", RedactPath("/uploads/"))
	assert.Equal(t, "/hooks/in/…", RedactPath("/hooks/in/ihk_secret"))
	assert.Equal(t, "/tasks/abc", RedactPath("/tasks/abc"))
	// The router serves every spelling: each must be redacted (HERO-265 review).
	assert.Equal(t, "/hooks/in/…", RedactPath("/Hooks/in/ihk_secret"))
	assert.Equal(t, "/downloads/…", RedactPath("/Downloads/tok"))
	assert.Equal(t, "/uploads/…", RedactPath("//uploads/tok"))
	assert.Equal(t, "/hooks/in/…", RedactPath("/hooks/IN/ihk_secret/"))
}
