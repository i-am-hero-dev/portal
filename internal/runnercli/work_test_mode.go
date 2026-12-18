package runnercli

import (
	"errors"
	"os"
	"os/exec"

	"go.uber.org/zap"
)

// startTest runs the test command in dir.
func (l *Loop) startTest(dir string) (done <-chan error, stop func(), err error) {
	cmd := exec.Command(l.TestCommand[0], l.TestCommand[1:]...) //nolint:gosec // fixed command from code, not from the hub
	cmd.Dir = dir
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	ch := make(chan error, 1)
	go func() { ch <- cmd.Wait() }()
	stop = func() {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			l.Log.Warn("kill test command", zap.Error(err))
		}
	}
	return ch, stop, nil
}
