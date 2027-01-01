//go:build integration

package storage_test

import (
	"runtime"
	"testing"
)

// watched is a test that notes its cleanup and its fatal errors.
type watched struct {
	testing.TB
	cleanup []func()
	fatal   int
}

func (w *watched) Helper()               {}
func (w *watched) Cleanup(f func())      { w.cleanup = append(w.cleanup, f) }
func (w *watched) Errorf(string, ...any) {}
func (w *watched) Fatalf(string, ...any) {
	w.fatal++
	runtime.Goexit()
}

// fatals is how many fatal errors f ends with. It runs on its own goroutine, which a
// fatal error ends.
func fatals(t *testing.T, f func(w *watched)) int {
	t.Helper()
	w := &watched{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(w)
	}()
	<-done
	for _, clean := range w.cleanup {
		clean()
	}
	return w.fatal
}
