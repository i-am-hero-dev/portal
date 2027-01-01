package main

import (
	"fmt"
	"os"
	"strings"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/pkg/version"
)

// readyFileEnv names the file in which the waiter says that it works. The
// deploy waits for it; without the variable nothing is written.
const readyFileEnv = "WAITER_READY_FILE"

// readyLine is what the deploy compares: the full commit of the build and the
// process, so that a file of an earlier waiter does not pass for this one.
func readyLine(source string, pid int) string {
	_, commit, _ := strings.Cut(source, "@")
	return fmt.Sprintf("%s %d\n", commit, pid)
}

// serve starts the worker, says that it is ready and blocks until the process
// is asked to stop or the worker fails for good (fatal).
func serve(w worker.Worker, fatal <-chan error, stop <-chan any, readyFile string) error {
	if err := w.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	defer w.Stop()
	if readyFile != "" {
		line := []byte(readyLine(version.Source, os.Getpid()))
		if err := os.WriteFile(readyFile, line, 0o600); err != nil { //nolint:gosec // the path comes from the service's own unit file
			return fmt.Errorf("write ready file: %w", err)
		}
	}
	select {
	case <-stop:
		return nil
	case err := <-fatal:
		return fmt.Errorf("worker stopped: %w", err)
	}
}

// onFatal returns the callback for the worker's options and the channel serve
// reads. Only the first error counts: the worker is stopped after it.
func onFatal(log *zap.Logger) (report func(error), fatal <-chan error) {
	ch := make(chan error, 1)
	report = func(err error) {
		select {
		case ch <- err:
		default:
			log.Error("worker error after a fatal one", zap.Error(err))
		}
	}
	return report, ch
}
