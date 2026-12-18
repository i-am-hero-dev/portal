package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewDatesView(t *testing.T) {
	c := time.Date(2026, 11, 26, 21, 28, 0, 0, time.UTC)
	later := c.Add(48 * time.Hour) // "now" is injected, so the test never depends on the clock
	v := newDatesView(c, c.Add(time.Millisecond), later)
	assert.Equal(t, "created 2026-11-26 21:28", v.Text)

	v = newDatesView(c, c.Add(27*time.Minute), later)
	assert.Equal(t, "updated 2026-11-26 21:55", v.Text, "not today: full date")
	assert.Contains(t, v.Title, "created 2026-11-26 21:28")

	v = newDatesView(c.Add(-time.Hour), c, c.Add(time.Hour))
	assert.Equal(t, "updated 21:28", v.Text, "today: time only")
}
