//go:build night

package runnercli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// freeze stops a process, such as a keeper that does not answer. A stopped keeper cannot
// end itself after a time alone, and when the test binary is killed no cleanup continues
// it. So a process of its own waits for the end of this one and continues it then. It
// sees the end by its input, which closes with whoever holds the other side.
func freeze(t *testing.T, pid int) {
	t.Helper()
	thaw := exec.Command("/bin/sh", "-c", `read -r _; kill -CONT "$0"`, strconv.Itoa(pid)) //nolint:gosec,noctx // our own process; it must outlive the test
	thaw.SysProcAttr = &syscall.SysProcAttr{Setsid: true}                                  // not killed with the test's group
	hold, err := thaw.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, thaw.Start())
	t.Cleanup(func() {
		assert.NoError(t, hold.Close())
		_ = thaw.Wait() //nolint:errcheck // the process may be gone: kill says so
	})
	require.NoError(t, syscall.Kill(pid, syscall.SIGSTOP))
}

// The tests below run this binary again, as one that freezes the process with this number
// or as one that holds such a pair and writes the number to this file.
const (
	frozenPID  = "IAMHERO_TEST_FROZEN_PID"
	frozenNote = "IAMHERO_TEST_FROZEN_NOTE"
)

func stopped(t *testing.T, pid int) bool {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // a number
	require.NoError(t, err)
	return strings.HasPrefix(strings.TrimSpace(string(out)), "T")
}

// untilTheEnd waits until the test that started this binary is gone.
func untilTheEnd(t *testing.T) {
	t.Helper()
	_, err := io.Copy(io.Discard, os.Stdin)
	require.NoError(t, err)
}

// again starts one test of this binary with a variable. It ends when this binary does.
func again(t *testing.T, test, variable string) *exec.Cmd {
	t.Helper()
	other := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+test+"$") //nolint:gosec // this binary
	other.Env = append(os.Environ(), variable)
	startHeld(t, other)
	return other
}

// startHeld starts a program that reads its input to the end. The input closes with this
// binary, also when that is killed and no cleanup runs.
func startHeld(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	input, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = input.Close()
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Error(err)
		}
		_ = cmd.Wait() //nolint:errcheck // it was killed
	})
}

// frozenByAnother returns a process that a second binary has frozen, and that binary.
func frozenByAnother(t *testing.T) (pid int, other *exec.Cmd) {
	t.Helper()
	frozen := exec.CommandContext(t.Context(), "/bin/cat")
	startHeld(t, frozen)
	pid = frozen.Process.Pid
	other = again(t, "TestFreeze_AKilledTestLeavesNothingStopped", frozenPID+"="+strconv.Itoa(pid))
	eventually(t, func() bool { return stopped(t, pid) }, 30*time.Second, 20*time.Millisecond)
	return pid, other
}

func TestFreeze_AKilledTestLeavesNothingStopped(t *testing.T) {
	if pid, err := strconv.Atoi(os.Getenv(frozenPID)); err == nil {
		freeze(t, pid)
		untilTheEnd(t)
		return
	}
	t.Parallel()
	pid, other := frozenByAnother(t)
	require.NoError(t, other.Process.Kill())
	require.Error(t, other.Wait())
	eventually(t, func() bool { return !stopped(t, pid) }, 10*time.Second, 20*time.Millisecond)
}

// The test above is killed while its process is frozen: that one ends too.
func TestFreeze_TheKilledTestLeavesNoProcess(t *testing.T) {
	if note := os.Getenv(frozenNote); note != "" {
		pid, _ := frozenByAnother(t)
		require.NoError(t, os.WriteFile(note+".new", []byte(strconv.Itoa(pid)), 0o600)) //nolint:gosec // the name comes from the test that started this
		require.NoError(t, os.Rename(note+".new", note))                                //nolint:gosec // as above
		untilTheEnd(t)
		return
	}
	t.Parallel()
	note := filepath.Join(t.TempDir(), "pid")
	holder := again(t, t.Name(), frozenNote+"="+note)
	eventually(t, func() bool { _, err := os.Stat(note); return err == nil }, 60*time.Second, 20*time.Millisecond)
	text, err := os.ReadFile(note) //nolint:gosec // a file of the test
	require.NoError(t, err)
	pid, err := strconv.Atoi(string(text))
	require.NoError(t, err)
	require.NoError(t, syscall.Kill(pid, 0))
	require.NoError(t, holder.Process.Kill())
	require.Error(t, holder.Wait())
	eventually(t, func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }, 10*time.Second, 20*time.Millisecond)
}
