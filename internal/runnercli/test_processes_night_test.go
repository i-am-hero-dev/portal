//go:build night

package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests can write any text into their arguments and variables, also lines that look
// like those of a process list. Only what belongs to the attempt is stopped.
func TestTestProcesses_TextOfAProcessNamesNoOther(t *testing.T) {
	t.Parallel()
	a := newAttempt(t)
	marked := testMark + "=" + a.name
	stranger := started(t, "/", nil, "/bin/sleep", "300").Process.Pid
	mention := started(t, "/", nil, "perl", "-e", "sleep 300", marked).Process.Pid // the mark is only its argument
	text := fmt.Sprintf("a\n%d 1 S node %s\n%d %%d S node\n", stranger, marked, stranger)
	up := filepath.Join(t.TempDir(), "up")
	mine := started(t, a.root, []string{"TEXT=" + fmt.Sprintf(text, os.Getpid())},
		"/bin/sh", "-c", `exec perl -e 'open(F, ">", $ARGV[0]); close F; sleep 300' "$1" "$(printf "$2" $$)"`, "x", up, text)
	waitUntil(t, exists(up), "the program with the text runs")

	shells, others, err := a.procs.look(t.Context())
	require.NoError(t, err)
	assert.Empty(t, shells)
	assert.Contains(t, others, mine.Process.Pid)
	assert.NotContains(t, others, stranger)
	assert.NotContains(t, others, mention)
}

// A program with the mark among its variables belongs to the attempt wherever it works.
func TestTestProcesses_TheMarkIsAVariable(t *testing.T) {
	t.Parallel()
	a := newAttempt(t)
	exe, err := os.Executable() // not a program of the system: macOS hides the variables of those
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "up")
	pid := started(t, "/", []string{"TEXT=one\ntwo", testMark + "=" + a.name, waitEnv + "=" + file}, exe, "-test.run=^TestWaitToBeStopped$").Process.Pid
	other := started(t, "/", []string{testMark + "=" + a.name + "0", waitEnv + "=" + file + "0"}, exe, "-test.run=^TestWaitToBeStopped$").Process.Pid
	waitUntil(t, func() bool {
		_, err1 := os.Stat(file)
		_, err2 := os.Stat(file + "0")
		return err1 == nil && err2 == nil
	}, "both programs run")
	_, others, err := a.procs.look(context.Background())
	require.NoError(t, err)
	assert.Contains(t, others, pid)
	assert.NotContains(t, others, other, "the mark of another attempt")
}

const waitEnv = "RUNNER_TEST_WAIT"

// TestWaitToBeStopped is the program of the test above.
func TestWaitToBeStopped(t *testing.T) {
	file := os.Getenv(waitEnv)
	if file == "" {
		t.Skip("a program for another test")
	}
	require.NoError(t, os.WriteFile(file, nil, 0o600)) //nolint:gosec // a file of the test
	time.Sleep(time.Minute)
}
