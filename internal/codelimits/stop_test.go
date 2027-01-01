package codelimits

import (
	"bufio"
	"bytes"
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

// A run that is stopped before its first finding ends with 2 and leaves no copy behind,
// whether it writes the git folder of the copy or the files of the tree.
func TestChecker_AStoppedRunRemovesTheCopy(t *testing.T) {
	root := repo(t, map[string]string{"notes.go": "package a\n"})
	put(t, root, "long.go", tooLong())
	for i := range 1500 {
		put(t, root, "many/"+strconv.Itoa(i)+".txt", "x\n")
	}
	for name, at := range map[string]string{"the git folder": "rules-tree-*", "the files": "rules-tree-*/many"} {
		for _, stop := range []os.Signal{syscall.SIGTERM, os.Interrupt} {
			t.Run(name+" "+stop.String(), func(t *testing.T) {
				temp := t.TempDir()
				var out, errs bytes.Buffer
				cmd := exec.Command(checker(t, false), "main") //nolint:gosec // built by the test
				cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = root, append(os.Environ(), "TMPDIR="+temp), &out, &errs
				require.NoError(t, cmd.Start())
				require.Eventually(t, func() bool {
					found, err := filepath.Glob(filepath.Join(temp, at))
					require.NoError(t, err)
					return len(found) > 0
				}, 30*time.Second, time.Millisecond)

				require.NoError(t, cmd.Process.Signal(stop))

				var exit *exec.ExitError
				require.True(t, errors.As(cmd.Wait(), &exit), out.String())
				assert.Equal(t, 2, exit.ExitCode(), errs.String())
				assert.Empty(t, out.String())
				left, err := filepath.Glob(filepath.Join(temp, "rules-tree-*"))
				require.NoError(t, err)
				assert.Empty(t, left)
			})
		}
	}
}

// Findings that began to be printed are all printed, and the run ends with 1.
func TestChecker_AStopAfterTheFirstFinding(t *testing.T) {
	const files = 1500 // their lines are more than a pipe holds, so the checker waits in the middle
	root := repo(t, map[string]string{})
	for i := range files {
		put(t, root, strings.Repeat("d", 60)+"/"+strconv.Itoa(i)+".go", tooLong())
	}
	cmd := exec.Command(checker(t, false), "main") //nolint:gosec // built by the test
	cmd.Dir = root
	pipe, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	out := bufio.NewReader(pipe)
	first, err := out.ReadString('\n')
	require.NoError(t, err)

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	time.Sleep(100 * time.Millisecond) // the signal is taken while the checker still waits
	rest, err := io.ReadAll(out)
	require.NoError(t, err)

	var exit *exec.ExitError
	require.True(t, errors.As(cmd.Wait(), &exit))
	assert.Equal(t, 1, exit.ExitCode())
	assert.Equal(t, files, strings.Count(first+string(rest), "rule: "))
}
