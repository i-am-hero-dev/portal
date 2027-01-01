package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/testshell"
)

// testMark is the variable that names the attempt in the environment of everything a
// test command starts.
const testMark = "IAMHERO_TEST_JOB"

// testProcesses finds the processes of one attempt, also those that left its process
// group. All that the command starts leads back to its testshell, which therefore ends
// last. When something else ended that shell, a process still belongs to the attempt
// when it has the mark in its environment, works in the folder of the attempt or has a
// parent that does. macOS hides the environment of its own programs, such as /bin/sleep.
type testProcesses struct {
	mark string // the value of testMark
	dir  string
	log  *zap.Logger
}

// unread notes what could not be read of a process: it ended, or is another user's. It
// then counts by what else is known of it, never by a part of the text.
func (p *testProcesses) unread(pid, field string, err error) {
	p.log.Debug("read a process", zap.String("pid", pid), zap.String("field", field), zap.Error(err))
}

type processLine struct {
	pid, parent int
	marked      bool
	shell       bool // the testshell of the attempt
}

// newProcessLine: marked is the mark as a variable, NAME=value. Only a variable of the
// process or the place of the mark in the arguments of a testshell counts, not any text.
func newProcessLine(pid, parent int, args, env []string, marked string) processLine {
	shell := testshell.Is(args, marked)
	return processLine{pid: pid, parent: parent, marked: shell || slices.Contains(env, marked), shell: shell}
}

// splitTexts splits texts that each end with a zero byte.
func splitTexts(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

// look returns the processes of the attempt that run now: the shells, and the others.
func (p *testProcesses) look(ctx context.Context) (shells, others []int, err error) {
	here, err := p.inFolder(ctx)
	if err != nil {
		return nil, nil, err
	}
	list, err := p.list(ctx, testMark+"="+p.mark)
	if err != nil {
		return nil, nil, err
	}
	own := map[int]bool{}
	for grew := true; grew; {
		grew = false
		for _, c := range list {
			if own[c.pid] || c.pid <= 1 || c.pid == os.Getpid() {
				continue
			}
			if c.marked || here[c.pid] || own[c.parent] || own[testshell.Responsible(c.pid)] {
				own[c.pid], grew = true, true
			}
		}
	}
	for _, c := range list {
		switch {
		case !own[c.pid]:
		case c.shell:
			shells = append(shells, c.pid)
		default:
			others = append(others, c.pid)
		}
	}
	return shells, others, nil
}

// kill ends every process of the attempt, the shell when nothing else is left: until
// then what a dying process still starts leads back to it. No error: none is left.
func (p *testProcesses) kill(ctx context.Context) error {
	var refused error
	for {
		shells, pids, err := p.look(ctx)
		if err != nil {
			return err
		}
		if len(pids) == 0 {
			pids = shells
		}
		if len(pids) == 0 {
			return nil
		}
		if ctx.Err() != nil {
			return errors.Join(fmt.Errorf("processes %v still run", pids), refused)
		}
		refused = nil
		for _, pid := range pids {
			if err = syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				refused = errors.Join(refused, fmt.Errorf("stop process %d: %w", pid, err))
			}
		}
		if refused != nil {
			return refused
		}
		sleepCtx(ctx, 20*time.Millisecond)
	}
}

// inFolder lists the user's processes whose working folder is that of the attempt or
// below it.
func (p *testProcesses) inFolder(ctx context.Context) (map[int]bool, error) {
	in := map[int]bool{}
	dir, err := filepath.EvalSymlinks(p.dir)
	if errors.Is(err, os.ErrNotExist) {
		return in, nil
	}
	if err != nil {
		return nil, fmt.Errorf("folder of the tests: %w", err)
	}
	at, err := p.folders(ctx)
	if err != nil {
		return nil, err
	}
	for number, folder := range at {
		if folder != dir && !strings.HasPrefix(folder, dir+"/") {
			continue
		}
		pid, err := strconv.Atoi(number)
		if err != nil {
			return nil, fmt.Errorf("number of a process: %w", err)
		}
		in[pid] = true
	}
	return in, nil
}
