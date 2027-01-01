//go:build night

package runnercli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"iamhero.dev/pkg/testfiles"
)

// processDir is a folder for a test that starts keepers from it. At the end
// of the test its keepers and their agents are killed and the folder removed:
// a keeper outlives its runner by design, and one whose agent waits for input
// never ends. They are found in the process list, because the runner may have
// removed the keeper's own folder already.
func processDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(keeperTestRoot, "iha-") // a unix socket path must be short
	require.NoError(t, err)
	t.Cleanup(func() {
		eventually(t, func() bool {
			pids := keepersOf(t, dir)
			for _, pid := range pids {
				if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
					t.Log("kill", pid, err)
				}
			}
			return len(pids) == 0
		}, 10*time.Second, 50*time.Millisecond, "keepers of %s are still there", dir)
		// Docker Desktop gives the folders of a removed container back a little later.
		end := time.Now().Add(10 * time.Second)
		gone := os.RemoveAll(dir)
		for ; gone != nil && time.Now().Before(end); gone = os.RemoveAll(dir) {
			time.Sleep(50 * time.Millisecond)
		}
		require.NoError(t, gone)
	})
	return dir
}

// keepersOf lists the keepers and scripted agents that run from dir. Only the
// program itself counts: somebody who reads a file of dir is not ours.
func keepersOf(t *testing.T, dir string) []int {
	out, err := exec.Command("ps", "-axww", "-o", "pid=,args=").Output() //nolint:noctx // runs in a cleanup, where t.Context() is over
	if err != nil {
		t.Error("ps:", err)
		return nil
	}
	var pids []int
	for line := range strings.Lines(string(out)) {
		id, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		command = strings.TrimSpace(command) + " "
		if !strings.HasPrefix(command, dir+"/iamhero keep ") && !strings.HasPrefix(command, "/bin/sh "+dir+"/claude ") {
			continue
		}
		if pid, err := strconv.Atoi(id); err == nil && pid > 1 {
			pids = append(pids, pid)
		}
	}
	return pids
}

func TestProcessDir_EndsOnlyItsKeepers(t *testing.T) {
	t.Parallel()
	// start runs a program until its input closes or it is killed.
	start := func(path string, args ...string) (ended chan error) {
		cmd := &exec.Cmd{Path: path, Args: args}
		in, err := cmd.StdinPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		ended = make(chan error, 1)
		go func() { ended <- cmd.Wait() }()
		t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill() })
		return ended
	}
	var keeper, agent, reader, editor chan error
	t.Run("a test with a keeper", func(t *testing.T) {
		dir := processDir(t)
		log, script := filepath.Join(dir, "agent.log"), filepath.Join(dir, "claude")
		require.NoError(t, os.WriteFile(log, []byte("line\n"), 0o600))
		testfiles.WriteProgram(t, script, []byte("#!/bin/sh\nread x\n"))
		keeper = start("/bin/sh", dir+"/iamhero keep", "-c", "read x")
		agent = start(script, script, "--verbose")
		reader = start("/usr/bin/tail", "tail", "-f", log)
		editor = start("/bin/sh", "vi", "-c", "read x", script)
		eventually(t, func() bool { return len(keepersOf(t, dir)) == 2 }, 5*time.Second, 20*time.Millisecond)
	})
	for name, own := range map[string]chan error{"keeper": keeper, "agent": agent} {
		select {
		case <-own:
		case <-time.After(5 * time.Second):
			t.Error(name, "still runs")
		}
	}
	for name, other := range map[string]chan error{"reader": reader, "editor": editor} {
		select {
		case err := <-other:
			t.Error(name, "of a file in the folder was ended:", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}
