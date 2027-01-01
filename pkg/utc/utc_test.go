package utc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNow_IsUTC(t *testing.T) {
	now := Now()
	assert.Equal(t, time.UTC, now.Location())
}

func TestFromTime_ConvertsToUTC(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	local := time.Date(2026, 1, 1, 12, 0, 0, 0, loc)
	result := FromTime(local)
	assert.Equal(t, time.UTC, result.Location())
}

func TestMustSetUTC_SetsLocalToUTC(t *testing.T) {
	MustSetUTC()
	assert.Equal(t, time.UTC, time.Local)
}

func TestDefaultTimeFn_ReturnsUTCTime(t *testing.T) {
	fn := DefaultTimeFn()
	before := time.Now().UTC()
	result := fn()
	after := time.Now().UTC()

	assert.Equal(t, time.UTC, result.Location())
	assert.True(t, !result.Before(before), "result should not be before before")
	assert.True(t, !result.After(after), "result should not be after after")
}

func TestRoundedTimeFn_ReturnsUTCTruncatedToMinute(t *testing.T) {
	fn := RoundedTimeFn()
	result := fn()

	assert.Equal(t, time.UTC, result.Location())
	// Truncated to minute means seconds and nanoseconds are zero.
	assert.Equal(t, 0, result.Second())
	assert.Equal(t, 0, result.Nanosecond())
}

func TestStopwatch_MeasuresFromItsStart(t *testing.T) {
	since := Stopwatch()
	first := since()
	assert.GreaterOrEqual(t, first, time.Duration(0))
	time.Sleep(2 * time.Millisecond)
	assert.GreaterOrEqual(t, since(), first+2*time.Millisecond)
}
