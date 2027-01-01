package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTranscript_UsageOnly(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	none, dropped := 0, 7
	in := &TranscriptInput{
		SessionID: "codex-t1", UsageOnly: true, UsageDropped: &none,
		Turns: []TurnInput{{At: "2026-12-01T09:00:00Z", Role: RoleUser, Text: "not kept"}},
		Usage: &[]UsageInput{{At: "2026-12-01T10:05:00Z", Model: "gpt-a", Out: 2}, {At: "2026-12-01T10:00:00Z", Model: "gpt-a", Out: 1}, {At: "bad", Model: "gpt-a"}},
	}
	got, err := NewTranscript(in, "mac", now)
	require.NoError(t, err)
	assert.False(t, got.HasTurns())
	assert.Empty(t, got.Turns)
	assert.True(t, got.UsageKnown)
	assert.Len(t, got.Usage, 2)
	assert.Equal(t, now.Add(-2*time.Hour), got.StartedAt)
	assert.Equal(t, now.Add(-115*time.Minute), got.LastAt)
	assert.Equal(t, got.LastAt, *got.UsageThrough)
	assert.Nil(t, got.UsageFrom)

	in.UsageDropped = &dropped
	got, err = NewTranscript(in, "mac", now)
	require.NoError(t, err)
	require.NotNil(t, got.UsageFrom, "older requests are missing")
	assert.Equal(t, got.StartedAt, *got.UsageFrom)

	for _, usage := range []*[]UsageInput{nil, {}, {{At: "bad", Model: "gpt-a"}}} {
		in.Usage = usage
		_, err = NewTranscript(in, "mac", now)
		assert.Error(t, err)
	}
	in.SessionID = "no/such id"
	_, err = NewTranscript(in, "mac", now)
	assert.Error(t, err)
}

func TestReadTranscriptHead_UsageOnlyNeedsNoTurn(t *testing.T) {
	id, err := ReadTranscriptHead([]byte(`{"session_id":"codex-t1","usage_only":true,"usage":[ cut here`), false)
	require.NoError(t, err)
	assert.Equal(t, "codex-t1", id)
	for _, body := range []string{
		`{"session_id":"s1","usage_only":false,"usage":[]}`,
		`{"session_id":"s1","usage_only":"yes"}`,
		`{"usage_only":true}`,
	} {
		_, err = ReadTranscriptHead([]byte(body), false)
		assert.Error(t, err, body)
	}
}
