package dockertool

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/ory/dockertest/v3"
)

var (
	availableOnce sync.Once
	available     bool
)

// Available reports whether a Docker daemon answers. Container-backed tests
// check it first so a machine without Docker (the runner's verify
// container, HERO-287) skips them instead of panicking in TestMain.
func Available() bool {
	availableOnce.Do(func() {
		pool, err := dockertest.NewPool("")
		available = err == nil && pool.Client.Ping() == nil
	})
	return available
}

// ExitIfUnavailable is for TestMain: with no Docker the whole package is
// skipped (exit 0, with a note on stderr) instead of panicking.
func ExitIfUnavailable(pkg string) {
	if !Available() {
		fmt.Fprintf(os.Stderr, "skip %s: docker is not available\n", pkg)
		os.Exit(0) //nolint:revive // called from TestMain, where exiting is the skip
	}
}

// SkipIfUnavailable skips one test that starts its own container.
func SkipIfUnavailable(t testing.TB) {
	t.Helper()
	if !Available() {
		t.Skip("docker is not available")
	}
}
