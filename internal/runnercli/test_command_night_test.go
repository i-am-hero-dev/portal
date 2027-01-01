//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The next runner ends what a killed one left, and starts no test before.
func TestTestJobs_ANewRunnerEndsWhatACrashedOneLeft(t *testing.T) {
	h := trainOf()
	l := trainLoop(t, h, "")
	a := l.testAttempt(jobID("8") + "-1")
	require.NoError(t, os.MkdirAll(a.root, 0o700))
	other := l.testAttempt(jobID("9") + "-1") // not in the folder: another runner's
	other.root = t.TempDir()
	other.procs.dir = other.root
	endWithTest(t, a)
	endWithTest(t, other)
	mine, theirs := filepath.Join(t.TempDir(), "mine"), filepath.Join(t.TempDir(), "theirs")
	const server = `perl -MPOSIX -e 'POSIX::setsid(); open(F, ">", $ARGV[0]); print F $$; close F; sleep 300' `
	for file, at := range map[string]*testAttempt{mine: a, theirs: other} {
		_, _, err := runTestCommand(context.Background(), at, at.root, server+file+" >/dev/null 2>&1 &\n"+untilWritten(file), time.Minute, newLogEnd(100))
		require.NoError(t, err)
	}
	require.True(t, alive(t, mine))
	runTrain(t, l)
	waitUntil(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.asked > 0 }, "it asks for jobs")
	assert.False(t, alive(t, mine))
	assert.NoDirExists(t, a.root)
	assert.True(t, alive(t, theirs))
	require.NoError(t, other.end(context.Background()))
	assert.False(t, alive(t, theirs))
}

// alive says whether the process that wrote its number to file still runs.
func alive(t *testing.T, file string) bool {
	t.Helper()
	text, err := os.ReadFile(file) //nolint:gosec // a file of the test
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	require.NoError(t, err)
	return syscall.Kill(pid, 0) == nil
}

// untilWritten waits in the shell until a program has written its number to file. No fixed
// time is enough on a busy machine.
func untilWritten(file string) string { return "while [ ! -s " + file + " ]; do :; done\n" }

// Whatever way the command ends, nothing that it started is left: not a child, not a
// server in a session of its own, also when it works elsewhere or is a program of the
// system, whose environment macOS hides.
func TestTestAttempt_EndStopsWhatTheCommandStarted(t *testing.T) {
	t.Parallel()
	const detach = `perl -MPOSIX -e 'POSIX::setsid(); open(F, ">", $ARGV[0]); print F $$; close F; chdir $ARGV[1]; exec "/bin/sleep", "300"' `
	const escape = `perl -MPOSIX -e 'fork and exit; POSIX::setsid(); chdir "/"; open(F, ">", $ARGV[0]); print F $$; close F; POSIX::close($_) for 3..255; %ENV = (); exec "/bin/sleep", "300"' `
	for name, tc := range map[string]struct {
		start, after string
		limit        time.Duration
		code         int
		slow         bool
	}{
		"a child":                     {start: "/bin/sleep 300 >/dev/null 2>&1 & echo $! > $PID", after: "exit 0", limit: time.Minute},
		"a server in its own session": {start: detach + "$PID . >/dev/null 2>&1 &", after: "sleep 1; exit 0", limit: time.Minute},
		"one that works elsewhere":    {start: detach + "$PID / >/dev/null 2>&1 &", after: "sleep 2.5; exit 0", limit: time.Minute},
		// Nothing of it leads back but the shell: its launcher ends at once, it has a session,
		// a folder and an environment of its own, and it holds no pipe.
		"one that leaves at once":                    {start: escape + "$PID >/dev/null 2>&1 </dev/null", after: "exit 0", limit: time.Minute},
		"the time limit":                             {start: detach + "$PID . >/dev/null 2>&1 &", after: "sleep 60", limit: 10 * time.Second, code: testExitSlow, slow: true},
		"a child that keeps the pipe past the limit": {start: "/bin/sleep 300 & echo $! > $PID", after: "exit 0", limit: 3 * time.Second},
		"a server that keeps the pipe":               {start: detach + "$PID . &", after: "sleep 1; exit 3", limit: time.Minute, code: 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pid, a := filepath.Join(t.TempDir(), "pid"), newAttempt(t)
			code, slow, err := runTestCommand(context.Background(), a, a.root, "PID="+pid+"; "+tc.start+"\n"+untilWritten("$PID")+tc.after, tc.limit, newLogEnd(100))
			require.NoError(t, err)
			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.slow, slow)
			require.NoError(t, a.endWithin(context.Background(), time.Minute))
			assert.False(t, alive(t, pid))
			assert.NoDirExists(t, a.root)
		})
	}
}
