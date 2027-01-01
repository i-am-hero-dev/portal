package runnercli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/testfiles"
)

// atOnce is how many of the t.Parallel tests run at the same time. Most of them
// wait for git and for agents.
const atOnce = "12"

var keeperTestRoot = "/tmp"

// On the Linux CI machines /run/user/<uid> is a private tmpfs. Keep the
// short socket paths, journals and temporary git checkouts there. Set TMPDIR
// only inside the test process, after go test has finished linking.
func useRuntimeDir() bool {
	if runtime.GOOS != "linux" || os.Getenv("TEST_DATA_IN_MEMORY") != "1" {
		return false
	}
	dir := "/run/user/" + strconv.Itoa(os.Getuid())
	if os.Getenv("XDG_RUNTIME_DIR") != dir {
		return false
	}
	if err := os.Setenv("TMPDIR", dir); err != nil {
		panic(err)
	}
	keeperTestRoot = dir
	return true
}

// atEnd removes what the tests of the night built, see main_night_test.go.
var atEnd = func() {}

// The night's tests that need MongoDB share one; a -parallel on the command line wins over atOnce.
func TestMain(m *testing.M) {
	flag.Parse()
	parallel := atOnce
	if useRuntimeDir() {
		parallel = "20"
		sweepKilledRuns(keeperTestRoot)
	}
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "test.parallel" })
	if !given {
		if err := flag.Set("test.parallel", parallel); err != nil {
			panic(err)
		}
	}
	// A program built with -race sleeps a second before it exits. The tests
	// start many, builtCLI among them.
	if os.Getenv("GORACE") == "" {
		if err := os.Setenv("GORACE", "atexit_sleep_ms=0"); err != nil {
			panic(err)
		}
	}
	// The repositories of the tests have an origin on GitHub. A fetch from there has to
	// fail at once: a slow ssh holds a test for minutes.
	if err := os.Setenv("GIT_SSH_COMMAND", "echo 'the tests have no ssh' >&2; false"); err != nil {
		panic(err)
	}
	// Several tests wait until an endpoint counts as away: 25 s each time as a runner does it.
	reachConnect, reachPause = 3, 100*time.Millisecond
	// The disk of the tests keeps finer times than a second. With the wait of a runner each
	// removal of a cache lists its 256 folders again and again.
	shardSettled = 20 * time.Millisecond
	sweepKilledRuns("/tmp")
	code := withOwnConfig(func() int {
		return withoutKeychain(func() int { return dockermongo.Main(m) })
	})
	atEnd()
	removeTemplates()
	// After the temporary folders are gone: go test would read through millions of their paths.
	if err := testfiles.ShortenJournal(); err != nil {
		fmt.Fprintln(os.Stderr, err) // the results are good without it
	}
	os.Exit(code)
}

// withOwnConfig points the config of the runner at a temporary folder: a test never takes the
// restart request of the machine's own runner. A live test on Linux finds the endpoint of the
// machine with IAMHERO_RUNNER_TOKEN_FILE=~/.config/iamhero/runner.
func withOwnConfig(run func() int) int {
	dir, err := os.MkdirTemp("", "iamhero-runnercli-config-")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(dir, "runner.json")); err != nil {
		panic(err)
	}
	if err := os.Unsetenv("IAMHERO_RUNNER_KEY_FILE"); err != nil { // it wins over the folder of the config
		panic(err)
	}
	return run()
}

// withoutKeychain points the lookups of tokens and endpoints at a file that is
// not there: a test never reads the developer's keychain. The live tests, which
// a person asks for, need the machine's own endpoint.
func withoutKeychain(run func() int) int {
	if os.Getenv("IAMHERO_RUNNER_TOKEN_FILE") != "" || os.Getenv("IAMHERO_KEEPER_CLAUDE") != "" {
		return run()
	}
	dir, err := os.MkdirTemp("", "iamhero-runnercli-")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("IAMHERO_RUNNER_TOKEN_FILE", filepath.Join(dir, "token")); err != nil {
		panic(err)
	}
	return run()
}
