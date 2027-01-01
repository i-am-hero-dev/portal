package runnercli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/testshell"
)

// testShell is the runner's side of a testshell.
type testShell struct {
	output *os.File
	read   chan struct{} // closed when all output is read
	ended  chan struct{} // closed when the command ended; then code and err are set
	code   int
	err    error
}

// startTestShell starts command in dir. The shell itself ends with the attempt.
func startTestShell(ctx context.Context, a *testAttempt, dir, command string, out io.Writer) (*testShell, error) {
	exe, err := a.shell, error(nil)
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	output, outputEnd, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	result, resultEnd, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, output.Close(), outputEnd.Close())
	}
	// Not cancelled with ctx: the shell ends after all that it started.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), exe, testshell.Args(testMark+"="+a.name, command)...) //nolint:gosec // the project's own command; the owner of this machine turned test jobs on
	killWholeGroup(cmd)
	cmd.Dir, cmd.Env = dir, a.env()
	cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = outputEnd, outputEnd, []*os.File{resultEnd}
	err = cmd.Start()
	if cerr := errors.Join(outputEnd.Close(), resultEnd.Close()); cerr != nil {
		a.log.Debug("close the runner's copy of the pipes", zap.Error(cerr))
	}
	if err != nil {
		return nil, errors.Join(err, output.Close(), result.Close())
	}
	s := &testShell{output: output, read: make(chan struct{}), ended: make(chan struct{})}
	go func() {
		defer close(s.read)
		if _, rerr := io.Copy(out, output); rerr != nil && !errors.Is(rerr, os.ErrClosed) {
			a.log.Warn("read the output of the tests", zap.Error(rerr))
		}
	}()
	go func() {
		text, rerr := io.ReadAll(result)
		if s.code, s.err = strconv.Atoi(strings.TrimSpace(string(text))); s.err != nil {
			s.err = errors.Join(errors.New("the shell of the tests ended before them"), rerr)
		}
		close(s.ended)
		// It is stopped by a signal: only its number has to be freed.
		a.log.Debug("the shell of the tests ended", zap.Error(errors.Join(cmd.Wait(), result.Close())))
	}()
	return s, nil
}

// readRest waits for the end of the output, not long: a process that is still there may
// hold it open.
func (s *testShell) readRest(log *zap.Logger) {
	late := time.NewTimer(5 * time.Second)
	defer late.Stop()
	select {
	case <-s.read:
	case <-late.C:
	}
	if err := s.output.Close(); err != nil {
		log.Debug("close the output of the tests", zap.Error(err))
	}
	<-s.read
}

// countdown starts a time span and returns how much of it is left, by the clock that
// nobody sets. Call done at the end.
func countdown(span time.Duration) (left func() time.Duration, done func()) {
	ctx, cancel := context.WithTimeout(context.Background(), span)
	end, _ := ctx.Deadline()
	return func() time.Duration { return time.Until(end) }, cancel
}
