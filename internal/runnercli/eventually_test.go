package runnercli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// eventually is require.Eventually on the goroutine of the test. There cond
// runs on another one, which goes on after the time is up: a require in it then
// panics after the end of the test and hides what failed. For a message about
// the state at the end of the wait use holds.
func eventually(t testing.TB, cond func() bool, limit, tick time.Duration, msgAndArgs ...any) {
	t.Helper()
	if !holds(cond, limit, tick) {
		require.Fail(t, "the condition did not hold in "+limit.String(), msgAndArgs...)
	}
}

// holds asks cond at once and then every tick, until it is true or the time is
// up.
func holds(cond func() bool, limit, tick time.Duration) bool {
	for end := time.After(limit); !cond(); {
		select {
		case <-end:
			return false
		case <-time.After(tick):
		}
	}
	return true
}
