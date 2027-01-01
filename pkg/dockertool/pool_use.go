package dockertool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"iamhero.dev/pkg/utc"
)

// gateFile is there when the servers of a pool may be ended once nobody uses them, see `use` in
// scripts/with-test-servers.sh.
const gateFile = "gate"

// gateLimit is how long the one who holds the gate may take, as in the script.
const gateLimit = 60 * time.Second

// uses has an open, locked file for each folder whose servers this process uses.
var uses struct {
	sync.Mutex
	files map[string]*os.File
}

// useServers notes that this process uses the servers of the folder, until it ends. The script
// that started them did so for its command and what that starts. A program between them may close
// the files it was given: a test binary that outlives it must not lose its servers.
func useServers(dir string) error {
	if dir == "" || !there(filepath.Join(dir, gateFile)) {
		return nil
	}
	uses.Lock()
	defer uses.Unlock()
	if uses.files[dir] != nil {
		return nil
	}
	gate, err := os.OpenFile(filepath.Join(dir, gateFile), os.O_RDWR, 0o600) //nolint:gosec // the folder the test run was given
	if err != nil {
		return err
	}
	defer gate.Close() //nolint:errcheck // nothing was written
	if err = lockWithin(gate, gateLimit); err != nil {
		return fmt.Errorf("wait for the gate: %w", err)
	}
	run, err := os.CreateTemp(dir, "run.")
	if err != nil {
		return err
	}
	if err = lockWithin(run, 0); err == nil {
		err = os.Remove(filepath.Join(dir, "idle"))
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(err, run.Close(), os.Remove(run.Name()))
	}
	if uses.files == nil {
		uses.files = map[string]*os.File{}
	}
	uses.files[dir] = run
	return nil
}

// lockWithin takes the lock of an open file, or fails when another has it for that long.
func lockWithin(f *os.File, limit time.Duration) error {
	for end := utc.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
		if err == nil || !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || utc.Now().After(end) {
			return err
		}
	}
}
