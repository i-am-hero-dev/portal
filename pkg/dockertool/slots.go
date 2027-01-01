package dockertool

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"iamhero.dev/pkg/utc"
)

// MongoSlots is how many test binaries of this user may have a MongoDB of their
// own at once, in all checkouts together. Go runs as many packages at once as
// the machine has cores, and three sessions testing at once had 27 servers: with
// the Docker daemon, which grows with every container, more than its machine has.
const MongoSlots = 8

// slotWait is how long a test binary waits for its turn. Then it goes on without
// one: go test ends it after 10 minutes, also when it only waited.
const slotWait = 4 * time.Minute

var slot struct {
	sync.Mutex
	held   *os.File
	gaveUp bool
}

// takeSlot waits for the turn of this test binary. It keeps the slot until it
// ends, however it ends: one that needs a second server never waits for itself.
func takeSlot(dir string, wait time.Duration) error {
	slot.Lock()
	defer slot.Unlock()
	if slot.held != nil || slot.gaveUp {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // our own folder
		return fmt.Errorf("the turns of the test databases: %w", err)
	}
	for end := utc.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		for i := range MongoSlots {
			f, err := os.OpenFile(filepath.Join(dir, strconv.Itoa(i)), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // our own folder
			if err != nil {
				return fmt.Errorf("the turns of the test databases: %w", err)
			}
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil { //nolint:gosec // a file descriptor fits an int
				slot.held = f
				return nil
			}
			_ = f.Close()
		}
		if utc.Now().After(end) {
			slot.gaveUp = true // its next servers do not wait again
			fmt.Fprintf(os.Stderr, "dockertool: no turn for a test database within %v, going on without one\n", wait)
			return nil
		}
	}
}

// slotDir is a folder of this user: on Linux all users share the folder for
// temporary files.
func slotDir() string {
	return filepath.Join(os.TempDir(), "iamhero-test-mongo-turns-"+strconv.Itoa(os.Getuid()))
}
