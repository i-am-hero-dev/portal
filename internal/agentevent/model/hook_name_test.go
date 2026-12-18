package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseHook_SessionName(t *testing.T) {
	h, err := ParseHook(map[string]any{"session_id": "s1", "_iamhero": map[string]any{"session_name": "  Fix login  "}})
	require.NoError(t, err)
	assert.Equal(t, "Fix login", h.SessionName)

	h, err = ParseHook(map[string]any{"session_id": "s1", "_iamhero": map[string]any{"session_name": strings.Repeat("я", 500)}})
	require.NoError(t, err)
	assert.LessOrEqual(t, len([]rune(h.SessionName)), MaxSessionTitle+20, "capped")
}

func TestSession_DisplayName(t *testing.T) {
	s := &Session{Name: "Fix login"}
	assert.Equal(t, "Fix login", s.DisplayName())
	s.Title = "Login bug"
	assert.Equal(t, "Login bug", s.DisplayName(), "the owner's title wins")
	s.Title = ""
	assert.Equal(t, "Fix login", s.DisplayName(), "cleared title shows the auto name again")
}

func TestCleanSessionName_DropsControlAndBidi(t *testing.T) {
	assert.Equal(t, "Fix login now", CleanSessionName(" Fix"+string(rune(0x202E))+"login\x00\tnow "))
}
