package service

import (
	"testing"
	"time"
)

// ShortMarkTimeout makes a result wait d for its mark, for one test.
func ShortMarkTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	was := markTimeout
	markTimeout = d
	t.Cleanup(func() { markTimeout = was })
}
