package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func always() bool { return true }

// said is an output that a test reads while it is written.
type said struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *said) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *said) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestTake_TheThirdOfTwoWaitsAndSaysSo(t *testing.T) {
	dir := t.TempDir()
	first, err := take(dir, 2, &said{}, time.Millisecond, always)
	require.NoError(t, err)
	second, err := take(dir, 2, &said{}, time.Millisecond, always)
	require.NoError(t, err)
	defer second.Close() //nolint:errcheck // a test

	var out said
	got := make(chan *os.File, 1)
	go func() {
		f, err := take(dir, 2, &out, time.Millisecond, always)
		assert.NoError(t, err)
		got <- f
	}()
	require.Eventually(t, func() bool { return out.String() != "" }, 10*time.Second, time.Millisecond)
	assert.Contains(t, out.String(), "2 test runs are on this machine already, waiting for a turn")
	select {
	case <-got:
		t.Fatal("three run at once")
	default:
	}
	require.NoError(t, first.Close())
	third := <-got
	require.NotNil(t, third)
	assert.Contains(t, out.String(), "my turn after")
	require.NoError(t, third.Close())
}

func TestTake_NobodyWaitsForItAnyMore(t *testing.T) {
	dir := t.TempDir()
	f, err := take(dir, 1, &said{}, time.Millisecond, always)
	require.NoError(t, err)
	defer f.Close() //nolint:errcheck // a test
	looks := 0
	_, err = take(dir, 1, &said{}, time.Millisecond, func() bool { looks++; return looks < 3 })
	assert.ErrorIs(t, err, errGone)
}

func TestNumber(t *testing.T) {
	for name, tc := range map[string]struct {
		set   string
		cores int
		want  int
	}{
		"a quarter of the cores": {"", 14, 3},
		"a small machine":        {"", 2, 1},
		"set by hand":            {"5", 14, 5},
	} {
		got, err := number(tc.set, tc.cores)
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, got, name)
	}
	for _, bad := range []string{"0", "-1", "two"} {
		_, err := number(bad, 14)
		assert.Error(t, err, bad)
	}
}

func TestEnvironment(t *testing.T) {
	last := func(flags string, cores int) string { return environment(nil, flags, cores)[1] }
	assert.Equal(t, "GOFLAGS=-p=3", last("", 14))
	assert.Equal(t, "GOFLAGS=-trimpath -p=3", last("-trimpath", 14))
	assert.Equal(t, "GOFLAGS=-trimpath -p=1", last("-trimpath", 1))
	assert.Equal(t, "GOFLAGS=-p=4 -trimpath", last("-p=4 -trimpath", 14))
	assert.True(t, slices.Contains(environment(nil, "", 14), held+"=1"))
}

func TestSetsP(t *testing.T) {
	for flags, want := range map[string]bool{
		"-p=1": true, "--p=1": true, "-trimpath --p=1": true, "-trimpath\t-p=1": true, "-trimpath\n-p=1 -v": true,
		"'-p=1'": true, `"--p=1" -v`: true, `'-ldflags=-X a.b=c' -p=1`: true,
		"": false, " ": false, "-trimpath": false, "-parallel=2": false, "-pgo=off": false, "-tags=x-p=1": false,
		`'-ldflags=-s -p=1'`: false, "-ldflags='-p=1": false, "'": false,
	} {
		assert.Equal(t, want, setsP(flags), "%q", flags)
	}
}

// Flags that only go env -w stored are not in the environment.
func TestRun_TheStoredFlagsStay(t *testing.T) {
	bin := build(t)
	for _, flags := range []string{"-trimpath -p=2", "--p=1", "-trimpath\t-p=1"} {
		stored := filepath.Join(t.TempDir(), "env")
		require.NoError(t, os.WriteFile(stored, []byte("GOFLAGS="+flags+"\n"), 0o600))
		cmd := exec.CommandContext(t.Context(), bin, "sh", "-c", `echo "$GOFLAGS"`) //nolint:gosec // our own script
		cmd.Env = append(os.Environ(), "CI=", held+"=", "GOFLAGS=", "GOENV="+stored, "GOCACHE="+t.TempDir())
		out, err := cmd.Output()
		require.NoError(t, err)
		assert.Equal(t, flags+"\n", string(out))
	}
}

// build is the program as the Makefile runs it.
func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "testslot")
	out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

// The command runs whole, with its own exit code. One inside another does not wait for itself.
func TestRun_OneInsideAnother(t *testing.T) {
	bin := build(t)
	cmd := exec.CommandContext(t.Context(), bin, bin, "sh", "-c", "echo ran; exit 3")
	cmd.Env = append(os.Environ(), "CI=", held+"=", "TEST_SLOTS=1", "GOCACHE="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, string(out))
	assert.Equal(t, 3, exit.ExitCode())
	assert.Equal(t, "ran\n", string(out))
}

// The shell that called a waiting one is killed: when its turn comes nothing is run.
func TestRun_TheCallerOfAWaitingOneIsKilled(t *testing.T) {
	bin, cache := build(t), t.TempDir()
	lock, err := take(filepath.Join(cache, "test-slots"), 1, &said{}, time.Millisecond, always)
	require.NoError(t, err)
	defer lock.Close() //nolint:errcheck // a test
	var out said
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `"$0" echo ran; true`, bin)
	cmd.Env = append(os.Environ(), "CI=", held+"=", "TEST_SLOTS=1", "GOCACHE="+cache)
	cmd.Stdout, cmd.Stderr = &out, &out
	require.NoError(t, cmd.Start())
	require.Eventually(t, func() bool { return out.String() != "" }, 30*time.Second, 10*time.Millisecond)
	require.NoError(t, cmd.Process.Kill())
	require.Error(t, cmd.Wait()) // returns when the waiting one has closed its output too
	assert.Contains(t, out.String(), errGone.Error())
	assert.NotContains(t, out.String(), "ran\n")
}

// free says whether the only turn of the cache can be had now.
func free(t *testing.T, cache string) bool {
	t.Helper()
	looks := 0
	f, err := take(filepath.Join(cache, "test-slots"), 1, &said{}, time.Millisecond, func() bool { looks++; return looks < 3 })
	if err != nil {
		require.ErrorIs(t, err, errGone)
		return false
	}
	require.NoError(t, f.Close())
	return true
}

// running starts the program with a shell script and waits until that says "runs".
func running(t *testing.T, cache, script string) *exec.Cmd {
	t.Helper()
	var out said
	cmd := exec.CommandContext(t.Context(), build(t), "sh", "-c", script, cache) //nolint:gosec // our own script
	cmd.Env = append(os.Environ(), "CI=", held+"=", "TEST_SLOTS=1", "GOCACHE="+cache)
	cmd.Stdout = &out
	require.NoError(t, cmd.Start())
	require.Eventually(t, func() bool { return out.String() == "runs\n" }, 30*time.Second, 10*time.Millisecond)
	return cmd
}

// lives is a shell that goes on until the file go is there, or its folder is gone. As a
// test binary, it does not end with the command that started it. After some minutes it
// ends by itself: a killed test leaves its folder there.
const lives = `(trap "" TERM; i=0; while [ -d "$0" ] && [ ! -e "$0/go" ] && [ $i -lt 3000 ]; do i=$((i+1)); sleep 0.05; done) >/dev/null 2>&1 & `

// The program or the command is ended by a signal, the tests go on: the turn is theirs.
func TestRun_TheTurnOutlivesTheKilledProgram(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		sig    syscall.Signal
	}{
		"the program is killed":      {lives + "echo runs; wait", syscall.SIGKILL},
		"the program is told to end": {lives + "echo runs; wait", syscall.SIGTERM},
		"an interrupt, then exit 1":  {lives + "echo runs; kill -INT $PPID; sleep 0.5; exit 1", 0},
		"only the command is killed": {lives + "echo runs; kill -KILL $$", 0},
	} {
		t.Run(name, func(t *testing.T) {
			cache := t.TempDir()
			cmd := running(t, cache, tc.script)
			if tc.sig != 0 {
				require.NoError(t, cmd.Process.Signal(tc.sig))
			}
			// Not cmd.Wait: that also waits for the shell, which has the output too.
			state, err := cmd.Process.Wait()
			require.NoError(t, err)
			assert.False(t, state.Success())
			assert.False(t, free(t, cache), "a second run would start beside the first")
			require.NoError(t, os.WriteFile(filepath.Join(cache, "go"), nil, 0o600))
			assert.Eventually(t, func() bool { return free(t, cache) }, 30*time.Second, 10*time.Millisecond)
		})
	}
}

// What a test leaves behind has the lock too, but the run is over.
func TestRun_AProcessLeftBehindKeepsNoTurn(t *testing.T) {
	cache := t.TempDir()
	cmd := running(t, cache, lives+"echo runs")
	require.NoError(t, cmd.Wait())
	assert.True(t, free(t, cache))
}
