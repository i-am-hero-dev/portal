//go:build night

package runnercli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// Link just the keeper once. Every session still starts under the service
// manager and execs the real keeper with the race mode of the parent test.
var keeperDir string

// Start linking before Parallel pauses the first retry test. The other
// tests can run while go build works. Capture the environment before any
// later sequential tests temporarily change it.
var startKeeperBuild = sync.OnceValue(func() func() (string, error) {
	env := os.Environ()
	ready := make(chan struct{})
	var exe string
	var err error
	go func() {
		defer close(ready)
		exe, err = buildKeeper(env)
	}()
	return func() (string, error) {
		<-ready
		return exe, err
	}
})

func parallelKeeper(t *testing.T) {
	t.Helper()
	result := startKeeperBuild()
	// placeKeeper joins the build after Mongo setup. Also join on early
	// failure, before TestMain removes the temporary directory.
	t.Cleanup(func() { _, _ = result() })
	t.Parallel()
}

func buildKeeper(env []string) (string, error) {
	dir, err := os.MkdirTemp(keeperTestRoot, "iha-cli-")
	if err != nil {
		return "", err
	}
	keeperDir = dir
	dst := filepath.Join(dir, "iamhero")
	args := append([]string{"build", "-buildvcs=false", "-o", dst}, raceFlag()...)
	cmd := exec.Command("go", append(args, "./testdata/keeper")...) //nolint:gosec,noctx // fixed target shared across tests
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("build keeper: %w\n%s", err, out)
	}
	return dst, nil
}

func placeKeeper(t *testing.T, path string) {
	t.Helper()
	testfiles.Reads(t, "testdata/keeper", "../keepercli")
	result := startKeeperBuild()
	exe, err := result()
	require.NoError(t, err)
	placeExecutable(t, exe, path)
}

// cli is the full command for TestKeeperClaudeRestart.
var cli struct {
	once sync.Once
	dir  string
	err  error
}

// builtCLI returns the iamhero command. The first test that asks builds it, and
// that takes minutes on a slow machine with an empty build cache: ask before
// you make anything that runs out, such as a run with its lease.
func builtCLI(t *testing.T) string {
	t.Helper()
	cli.once.Do(func() {
		if cli.dir, cli.err = os.MkdirTemp("/tmp", "iha-cli-"); cli.err != nil {
			return
		}
		args := append([]string{"build", "-o", filepath.Join(cli.dir, "iamhero")}, raceFlag()...)
		out, err := exec.Command("go", append(args, "../../cmd/iamhero")...).CombinedOutput() //nolint:gosec,noctx // builds this repo, for every test and not only this one
		if err != nil {
			cli.err = fmt.Errorf("build the iamhero command: %w\n%s", err, out)
			return
		}
		dirs, err := exec.Command("go", "list", "-deps", "-f", `{{with .Module}}{{if .Main}}{{$.Dir}}{{end}}{{end}}`, "../../cmd/iamhero").Output() //nolint:noctx // as above
		cli.err = err
		if err == nil {
			// Go caches the whole package. Register the inputs once per
			// build, not once for each session that uses the same executable.
			testfiles.Reads(t, append(strings.Fields(string(dirs)), "../../go.mod", "../../go.sum")...)
		}
	})
	require.NoError(t, cli.err)
	return filepath.Join(cli.dir, "iamhero")
}

// raceFlag is -race when this test was built with it. The build then takes the
// packages that were compiled for the tests; without it, it compiles them all
// again, which took two minutes in CI.
func raceFlag() []string {
	info, ok := debug.ReadBuildInfo()
	if ok && slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"}) {
		return []string{"-race"}
	}
	return nil
}

// placeCLI puts the iamhero command at path: a test finds its own processes by
// the folder they were started from.
func placeCLI(t *testing.T, path string) {
	t.Helper()
	placeExecutable(t, builtCLI(t), path)
}

func placeExecutable(t *testing.T, built, path string) {
	t.Helper()
	if os.Link(built, path) == nil {
		return
	}
	// Another disk.
	raw, err := os.ReadFile(built) //nolint:gosec // the command built above
	require.NoError(t, err)
	testfiles.WriteProgram(t, path, raw)
}

// removeCLI removes the command when the tests are over.
func removeCLI() {
	if keeperDir != "" {
		_ = os.RemoveAll(keeperDir)
	}
	if cli.dir != "" {
		_ = os.RemoveAll(cli.dir)
	}
}
