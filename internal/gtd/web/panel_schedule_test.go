package web

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Saving only a reason must not move a date with a time to midnight.
func TestChangedDay(t *testing.T) {
	at := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)
	assert.Nil(t, changedDay("2026-12-20", &at), "the same day keeps the time")
	assert.Equal(t, "2026-12-21", *changedDay("2026-12-21", &at))
	assert.Empty(t, *changedDay("", &at), "an emptied field clears the date")
	assert.Equal(t, "2026-12-20", *changedDay("2026-12-20", nil))
}
