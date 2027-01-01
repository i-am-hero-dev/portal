package usagelimit

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	require.NoError(t, err)
	return l
}

func TestDetect_WhatTheProgramsSay(t *testing.T) {
	// Half past nine in the evening on the computer of the agent.
	now := time.Date(2026, 5, 4, 21, 30, 0, 0, zone(t, "Europe/Kyiv")) // 18:30 UTC
	for said, want := range map[string]string{
		"You've hit your session limit · resets 1:40am (Asia/Tokyo)":                                "2026-05-04T16:40:00Z +1d",
		"You've hit your weekly limit · resets May 9 at 10am (Asia/Tokyo)":                          "2026-05-09T01:00:00Z",
		"Claude usage limit reached. Your limit will reset at 7pm (UTC).":                           "2026-05-04T19:00:00Z",
		"You've hit your weekly limit · resets Jan 3 at 10am (UTC)":                                 "2027-01-03T10:00:00Z",
		"You’ve hit your usage limit. Upgrade, visit https://example.com or try again at 10:47 PM.": "2026-05-04T19:47:00Z",
		"You’ve hit your usage limit. Visit https://example.com or try again at 4:57 AM.":           "2026-05-05T01:57:00Z",
		"You’ve hit your usage limit. Try again at Dec 17th, 2026 1:15 AM.":                         "2026-12-16T23:15:00Z",
		"You've hit your limit · resets 12am (UTC)":                                                 "2026-05-05T00:00:00Z",
		"You've hit your usage limit.":                                                              "",
		"You've hit your Opus limit · resets 3pm (Mars/Olympus)":                                    "",
		"You've hit your usage limit · resets 7":                                                    "",
		"You've hit your weekly limit · resets Feb 30 at 10am (UTC)":                                "",
		"usage_limit_exceeded": "",
	} {
		stop, ok := Detect(said, now)
		if !assert.True(t, ok, said) {
			continue
		}
		if want == "" {
			assert.Zero(t, stop.ResetAt, said)
			continue
		}
		stamp, plus, _ := strings.Cut(want, " ")
		at, err := time.Parse(time.RFC3339, stamp)
		require.NoError(t, err)
		if plus != "" {
			at = at.AddDate(0, 0, 1)
		}
		assert.Equal(t, at, stop.ResetAt, said)
		assert.False(t, stop.Unsure, said)
	}
}

// A gateway answers a used-up plan and a short throttling with the same words: only
// the measured state of the login tells them apart.
func TestConfirm_ABareRefusal(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	reset := now.Add(3 * time.Hour)
	usedUp := Measured{Refused: true, ResetAt: reset}
	for _, said := range []string{
		"API Error: Request rejected (429) · This request would exceed your account's rate limit.",
		"API Error: 429 too many requests, slow down",
		"API Error: 503 gateway: no account available (all disabled or cooling down)",
	} {
		stop, ok := Detect(said, now)
		require.True(t, ok, said)
		require.True(t, stop.Unsure, said)
		assert.False(t, stop.Confirm(Measured{}, now), "a throttling")
		assert.False(t, stop.Confirm(usedUp, reset.Add(time.Second)), "the window that was full is over")
		assert.False(t, stop.Confirm(Measured{Refused: true, ResetAt: now.Add(30 * 24 * time.Hour)}, now), "no plan resets that late")
		assert.Zero(t, stop.ResetAt)
		assert.True(t, stop.Confirm(usedUp, now))
		assert.Equal(t, reset, stop.ResetAt)
	}
}

func TestConfirm_TheMeasuredReset(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	usedUp := Measured{Refused: true, ResetAt: now.Add(5 * time.Hour)}
	stop := &Stop{}
	require.True(t, stop.Confirm(usedUp, now))
	var w Waits
	until, ok := w.Next(stop, now)
	require.True(t, ok)
	assert.Equal(t, now.Add(5*time.Hour+cushion), until, "no guess of 15 minutes")

	named := &Stop{ResetAt: now.Add(time.Hour)}
	require.True(t, named.Confirm(usedUp, now))
	assert.Equal(t, now.Add(time.Hour), named.ResetAt, "what the message says comes first")
	unknown := &Stop{}
	require.True(t, unknown.Confirm(Measured{}, now))
	assert.Zero(t, unknown.ResetAt)
}

func TestFromClaude(t *testing.T) {
	m, ok := FromClaude([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1777903200,"rateLimitType":"five_hour"}}`))
	require.True(t, ok)
	assert.Equal(t, Measured{Refused: true, ResetAt: time.Unix(1777903200, 0).UTC()}, m)
	m, ok = FromClaude([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1777903200}}`))
	require.True(t, ok)
	assert.Zero(t, m)
	for _, raw := range []string{`{"type":"assistant","text":"rate_limit_event"}`, `{"type":"rate_limit_event"}`, `not json`} {
		_, ok = FromClaude([]byte(raw))
		assert.False(t, ok, raw)
	}
}

// Codex offers credits in the same sentence as the reset.
func TestDetect_CreditsBesideAReset(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	stop, ok := Detect("You've hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:05 PM.", now)
	require.True(t, ok)
	assert.Equal(t, now.Add(3*time.Hour+5*time.Minute), stop.ResetAt)
}

// A failure taken for a limit would wait for hours instead of being told.
func TestDetect_NotALimit(t *testing.T) {
	for _, said := range []string{
		"",
		"agent turn failed",
		"API Error: 500 internal server error",
		"API Error: 503 upstream connect error",
		"Prompt is too long",
		"You've hit your monthly spend limit · /usage-credits to raise it",
		"You're out of usage credits",
		`API Error: 429 {"error":{"type":"insufficient_quota"}}`,
		"API Error: 429 the budget of this key has been exceeded",
		"I added a test for the text \"You've hit your usage limit\" and it is red.",
		"The recursion limit reached its maximum",
		"size limit reached",
	} {
		_, ok := Detect(said, time.Now())
		assert.False(t, ok, said)
	}
}

func TestDetect_AClockTimeThatJustPassedIsToday(t *testing.T) {
	now := time.Date(2026, 5, 4, 15, 0, 20, 0, time.UTC)
	stop, ok := Detect("You've hit your session limit · resets 3pm (UTC)", now)
	require.True(t, ok)
	assert.Equal(t, now.Truncate(time.Minute), stop.ResetAt)
}

func TestWaits_ANamedReset(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	var w Waits
	until, ok := w.Next(&Stop{ResetAt: now.Add(3 * time.Hour)}, now)
	require.True(t, ok)
	assert.Equal(t, now.Add(3*time.Hour+cushion), until)

	until, ok = w.Next(&Stop{ResetAt: now.Add(-time.Minute)}, now)
	require.True(t, ok)
	assert.True(t, until.After(now.Add(time.Minute)), "it does not ask again at once")

	_, ok = w.Next(&Stop{ResetAt: now.Add(9 * 24 * time.Hour)}, now)
	assert.False(t, ok, "no plan resets that late")
}

func TestWaits_WithoutAResetEndAfterADay(t *testing.T) {
	start := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	var w Waits
	now, n := start, 0
	for {
		until, ok := w.Next(&Stop{}, now)
		if !ok {
			break
		}
		gap := until.Sub(now)
		assert.GreaterOrEqual(t, gap, 15*time.Minute)
		assert.LessOrEqual(t, gap, time.Hour)
		now = until
		n++
	}
	assert.GreaterOrEqual(t, now.Sub(start), maxBlind)
	assert.Less(t, n, 30)
}

func TestWaits_NeverForEver(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	var w Waits
	for range maxStops {
		_, ok := w.Next(&Stop{ResetAt: now}, now)
		require.True(t, ok)
	}
	_, ok := w.Next(&Stop{ResetAt: now}, now)
	assert.False(t, ok)
}
