package sessionrelay

import (
	"sync"
	"testing"
)

// testLogf is t.Logf that goes quiet once the test's cleanup starts. A
// delivered message's answer runs on its own goroutine (up to answerWait) and
// may still log after the test is over; logging to a finished test is a data
// race inside package testing.
func testLogf(t *testing.T) func(string, ...any) {
	t.Helper()
	var mu sync.Mutex
	done := false
	t.Cleanup(func() {
		mu.Lock()
		done = true
		mu.Unlock()
	})
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			t.Logf(format, args...)
		}
	}
}
