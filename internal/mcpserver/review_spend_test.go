package mcpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReviewFrom(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, now.Add(-time.Hour), reviewFrom(now.Add(-time.Hour), now))
	assert.Equal(t, now.Add(-2*time.Hour), reviewFrom(now.Add(-26*time.Hour), now), "the day before was not all this review")
}
