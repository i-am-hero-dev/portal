// Package testshell is the process above the command of a test job. Everything the
// command starts can be traced back to it, whatever becomes of the processes between:
// on Linux an orphan becomes its child, on macOS each descendant keeps naming it as the
// process responsible for it. A new session, folder or environment changes neither.
//
// Being responsible for itself, the program needs its own permission of macOS where files
// are guarded, such as an external disk: the installed iamhero has the one of the runner,
// which is the same program. One built by hand makes macOS ask.
//
// It runs until it is killed: while it is there, nothing that belongs to it is lost.
package testshell

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Name is the command of the iamhero program that calls Run.
const Name = "test-shell"

// resultFD is the pipe on which the exit code goes back.
const resultFD = 3

// again tells the program that it has already replaced itself, see own.
const again = "again"

// Args are the arguments of the iamhero program that run command under mark. The mark
// is among them so that a list of processes shows whose shell it is.
func Args(mark, command string) []string { return []string{Name, mark, command} }

// Is says whether a process with these arguments, the program first, is the shell of mark.
func Is(args []string, mark string) bool {
	return len(args) > 3 && args[1] == Name && args[2] == mark
}

// Run runs the command and writes its exit code to resultFD. It returns only when the
// command could not be started. args are those of Args, without the name.
func Run(args []string) error {
	if len(args) < 2 {
		return errors.New("test-shell: the runner starts this by itself")
	}
	result := os.NewFile(resultFD, "result")
	if _, err := result.Stat(); err != nil {
		return fmt.Errorf("test-shell: no pipe for the result: %w", err)
	}
	if err := own(args); err != nil {
		return fmt.Errorf("test-shell: %w", err)
	}
	syscall.CloseOnExec(resultFD)
	sh, err := exec.LookPath("sh")
	if err != nil {
		return fmt.Errorf("test-shell: %w", err)
	}
	pid, err := syscall.ForkExec(sh, []string{"sh", "-c", args[1]}, &syscall.ProcAttr{
		Env: os.Environ(), Files: []uintptr{0, 1, 2}, Sys: &syscall.SysProcAttr{Setpgid: true}, // its "kill 0" does not reach this process
	})
	if err != nil {
		return fmt.Errorf("start the tests: %w", err)
	}
	for {
		var how syscall.WaitStatus
		ended, werr := syscall.Wait4(-1, &how, 0, nil) // on Linux also the orphans
		switch {
		case errors.Is(werr, syscall.EINTR):
		case werr != nil: // no child is left
			time.Sleep(time.Hour)
		case ended == pid:
			if err = report(result, how); err != nil {
				return err
			}
		}
	}
}

// report sends the exit code. The output is let go before, so that its reader sees the
// end when no child holds it.
func report(result *os.File, how syscall.WaitStatus) error {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	for _, fd := range []int{1, 2} {
		if err = replaceFD(int(null.Fd()), fd); err != nil {
			return fmt.Errorf("let the output go: %w", err)
		}
	}
	code := how.ExitStatus()
	if how.Signaled() {
		code = 128 + int(how.Signal())
	}
	if _, err = fmt.Fprintln(result, code); err != nil && !errors.Is(err, syscall.EPIPE) { // the runner is gone: the next one ends this
		return err
	}
	return errors.Join(result.Close(), null.Close())
}
