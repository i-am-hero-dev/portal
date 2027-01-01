//go:build unix

package hookcli

import (
	"os"
	"syscall"
)

// tryLock takes the lock on f, or returns errLocked while another process has it. It ends
// when f is closed, also by the end of the process.
func tryLock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
	if err == syscall.EWOULDBLOCK || err == syscall.EINTR {            //nolint:errorlint // the plain errno of a system call
		return errLocked
	}
	return err
}
