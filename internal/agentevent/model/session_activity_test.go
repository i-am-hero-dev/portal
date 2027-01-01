package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestActivityStrip(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 7, 30, 0, time.UTC)
	start := ActivityStart(now)
	assert.Equal(t, time.Date(2026, 12, 20, 8, 10, 0, 0, time.UTC), start, "the slot of now is the last one")

	var s ActivityStrip
	s.Add(now, start, 2)
	s.Add(now.Add(-time.Minute), start, 1)
	s.Add(start, start, 1)
	s.Add(start.Add(-time.Second), start, 5)
	s.Add(start.Add(ActivityWindow), start, 5)
	assert.Equal(t, 3, s[ActivitySlots-1])
	assert.Equal(t, 1, s[0])
	assert.Equal(t, 2, s.Busy(), "what is outside is left out")
}

func TestCountsAsWork(t *testing.T) {
	for _, h := range []string{HookPostToolUse, HookUserPrompt, "SessionStart"} {
		assert.True(t, CountsAsWork(h), h)
	}
	for _, h := range []string{HookStop, HookSessionEnd, HookNotification, HookSubagentStop} {
		assert.False(t, CountsAsWork(h), h)
	}
}
