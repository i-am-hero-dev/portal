package runnercli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// started runs a program in a group of its own. At the end of the test the group is
// stopped, and nothing of it is left.
func started(t *testing.T, dir string, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(context.WithoutCancel(t.Context()), name, args...)
	killWholeGroup(cmd)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		group := -cmd.Process.Pid
		assert.NoError(t, syscall.Kill(group, syscall.SIGKILL), "it ended by itself")
		var ended *exec.ExitError
		if err := cmd.Wait(); assert.ErrorAs(t, err, &ended) {
			assert.Equal(t, "signal: killed", ended.Error())
		}
		waitUntil(t, func() bool { return errors.Is(syscall.Kill(group, 0), syscall.ESRCH) }, "nothing of the program is left")
	})
	return cmd
}

func TestNewProcessLine(t *testing.T) {
	t.Parallel()
	const mark = testMark + "=x-1"
	for name, tc := range map[string]struct {
		args, env     []string
		marked, shell bool
	}{
		"a variable":              {args: []string{"node"}, env: []string{"A=1", mark}, marked: true},
		"another attempt":         {args: []string{"node"}, env: []string{mark + "0"}},
		"a line of a variable":    {args: []string{"node"}, env: []string{"A=1\n" + mark}},
		"an argument":             {args: []string{"grep", mark}},
		"the shell":               {args: []string{"/opt/iamhero", "test-shell", mark, "make test"}, marked: true, shell: true},
		"the shell of another":    {args: []string{"/opt/iamhero", "test-shell", mark + "0", "make test"}},
		"text that names a shell": {args: []string{"echo", "x test-shell " + mark + " y"}},
		"nothing could be read":   {},
	} {
		assert.Equal(t, processLine{pid: 7, parent: 3, marked: tc.marked, shell: tc.shell}, newProcessLine(7, 3, tc.args, tc.env, mark), name)
	}
}
