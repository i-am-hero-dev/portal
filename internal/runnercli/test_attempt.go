package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// testAttempt is one try of a test job on this machine: its folder and all that its
// command started. The name holds the number of the lease, so a job that comes back
// here never meets the folder of its earlier try.
type testAttempt struct {
	name, root string
	procs      *testProcesses
	docker     *testDocker // nil: the machine has none, or the attempt is of an earlier runner
	shell      string      // the program that has the command testshell.Name
	log        *zap.Logger
}

var attemptRe = regexp.MustCompile(`^[0-9a-f]{24}-[0-9]+$`)

func (l *Loop) testAttempt(name string) *testAttempt {
	root := filepath.Join(l.Cfg.DataDir, testsDir, name)
	log := l.Log.With(zap.String("attempt", name))
	return &testAttempt{name: name, root: root, procs: &testProcesses{mark: name, dir: root, log: log}, shell: l.testShell, log: log}
}

// openDocker gives the attempt its Docker socket; without one it works without Docker.
func (a *testAttempt) openDocker(ctx context.Context) error {
	addr, err := dockerAddress(ctx)
	if err == nil {
		a.docker, err = startTestDocker(addr, a.name, a.root, a.log)
	}
	return err
}

// env is the environment of the command.
func (a *testAttempt) env() []string {
	socket := noDocker
	if a.docker != nil {
		socket = "unix://" + a.docker.socket
	}
	return append(testEnv(os.Environ()), "DOCKER_HOST="+socket, testMark+"="+a.name)
}

// end stops everything the attempt started and removes its folder. After an error
// something may still be there: the folder stays, by which end can be tried again,
// also by the next runner.
func (a *testAttempt) end(ctx context.Context) error {
	if err := a.procs.kill(ctx); err != nil {
		return err
	}
	if a.docker != nil {
		if err := a.docker.close(); err != nil {
			return err
		}
	}
	addr, err := os.ReadFile(filepath.Join(a.root, dockerNote))
	switch {
	case err == nil:
		if err = removeTestDocker(ctx, execOutput, string(addr), a.name); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("read which Docker the tests used: %w", err)
	}
	if err = os.RemoveAll(a.root); err != nil {
		return fmt.Errorf("remove the folder of the tests: %w", err)
	}
	return nil
}

// endWithin tries end again until it works or the time is over.
func (a *testAttempt) endWithin(ctx context.Context, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		err := a.end(ctx)
		if err == nil {
			return nil
		}
		if sleepCtx(ctx, time.Second); ctx.Err() != nil {
			return fmt.Errorf("could not stop what the tests left running: %w", err)
		}
	}
}

// endLeftTests ends the attempts of an earlier runner that crashed or was killed. It
// returns when none is left: no test starts beside what may hold its ports.
func (l *Loop) endLeftTests(ctx context.Context) {
	l.testsStuck.Add(1)
	over := make(chan struct{})
	go func() {
		defer close(over)
		defer l.testsStuck.Add(-1)
		l.endLeft(ctx)
	}()
	l.overOrStopped(ctx, over)
}

func (l *Loop) endLeft(ctx context.Context) {
	dir := filepath.Join(l.Cfg.DataDir, testsDir)
	for ctx.Err() == nil {
		err := l.endAttemptsIn(ctx, dir)
		if err == nil {
			return
		}
		l.Log.Warn("test jobs wait: an earlier one is not stopped yet", zap.Error(err))
		sleepCtx(ctx, 30*time.Second)
	}
}

func (l *Loop) endAttemptsIn(ctx context.Context, dir string) error {
	left, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, f := range left {
		if attemptRe.MatchString(f.Name()) {
			err = errors.Join(err, l.testAttempt(f.Name()).endWithin(ctx, time.Minute))
		} else {
			err = errors.Join(err, os.RemoveAll(filepath.Join(dir, f.Name())))
		}
	}
	return err
}

// runTest makes the clone and runs the command in it. The caller ends the attempt.
func (l *Loop) runTest(ctx context.Context, j *proto.TestJob, a *testAttempt, out *logEnd) *proto.TestReport {
	if err := os.MkdirAll(filepath.Dir(a.root), 0o700); err != nil {
		return brokenTest(err)
	}
	if err := os.Mkdir(a.root, 0o700); err != nil {
		return brokenTest(err)
	}
	dir := filepath.Join(a.root, "clone", filepath.Base(j.Repo))
	if err := os.Mkdir(filepath.Dir(dir), 0o700); err != nil {
		return brokenTest(err)
	}
	if err := l.workspace().cloneAt(ctx, j.ID, j.Repo, j.SHA, dir); err != nil {
		return brokenTest(fmt.Errorf("could not prepare the commit: %w", err))
	}
	if err := a.openDocker(ctx); err != nil {
		fmt.Fprintf(out, "The tests run without Docker: %v\n", err)
	}
	limit := time.Duration(j.LimitSeconds) * time.Second
	code, slow, err := runTestCommand(ctx, a, dir, j.Command, limit, out)
	switch {
	case err != nil:
		return brokenTest(err)
	case slow:
		return &proto.TestReport{State: proto.TestFailed, ExitCode: &code, Reason: "stopped after its time limit of " + limit.String()}
	case code != 0:
		return &proto.TestReport{State: proto.TestFailed, ExitCode: &code}
	}
	return &proto.TestReport{State: proto.TestPassed, ExitCode: &code}
}

func brokenTest(err error) *proto.TestReport {
	return &proto.TestReport{State: proto.TestBroken, Reason: trimReason(strings.TrimSpace(err.Error()))}
}
