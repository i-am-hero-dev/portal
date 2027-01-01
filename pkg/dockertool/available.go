package dockertool

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ory/dockertest/v3"
)

var (
	availableOnce sync.Once
	available     bool
)

// dockerEnv holds the version of Docker and the ids of our images; make sets it.
const dockerEnv = "TEST_DOCKER"

// Available reports whether a Docker daemon answers. Container-backed tests
// check it first so a machine without Docker (the runner's verify
// container, HERO-287) skips them instead of panicking in TestMain.
func Available() bool {
	availableOnce.Do(func() {
		pool, err := dockertest.NewPool("")
		available = err == nil && Answers(pool) == nil
	})
	return available
}

// died reports that Docker answered when `make test` began: make puts its
// version and our images in TEST_DOCKER. Tests are not skipped then, or a
// Docker that died on the way would leave the run green. Go's test cache also
// knows the state of Docker by this variable, so call it before Available.
func died() bool {
	wasUp := strings.TrimSpace(os.Getenv(dockerEnv)) != ""
	return wasUp && !Available()
}

// ExitIfUnavailable is for TestMain: with no Docker the whole package is
// skipped (exit 0, with a note on stderr) instead of panicking.
func ExitIfUnavailable(pkg string) {
	if died() {
		fmt.Fprintf(os.Stderr, "%s: %v\n", pkg, ErrDockerDown)
		os.Exit(1) //nolint:revive // called from TestMain
	}
	if !Available() {
		fmt.Fprintf(os.Stderr, "skip %s: docker is not available\n", pkg)
		os.Exit(0) //nolint:revive // called from TestMain, where exiting is the skip
	}
}

// SkipIfUnavailable skips one test that starts its own container.
func SkipIfUnavailable(t testing.TB) {
	t.Helper()
	if died() {
		t.Fatal(ErrDockerDown)
	}
	if !Available() {
		t.Skip("docker is not available")
	}
}
