package dockertool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"iamhero.dev/pkg/utc"
)

// PoolEnv names a folder with one file per server that is there for all tests, such
// as 1.mongo and 1.redis; the file holds its URI, for MongoDB also its host name. scripts/with-test-servers.sh makes
// it: on a developer's machine one MongoDB and one Redis for all checkouts, in CI for
// one run. A container takes 10 to 25 s to start, in every package that needs one.
// Without the folder each package starts its own, and also when no server of the machine
// answers; in a run with servers of its own the test fails then, see OnlyShared.
const PoolEnv = "TEST_SERVER_POOL"

// ServersEnv says how the shared servers of this run are started: a checksum of the
// script that does it, empty when each package starts its own.
const ServersEnv = "TEST_SERVERS"

// dead are the servers that did not answer or were not ours: asking one takes seconds, and
// a package may ask for a server many times. That a server was good is not kept: it may
// have ended since, and another one may have its port. But it is asked twice before it
// counts as dead: one slow answer on a busy machine is not the end of it.
var dead struct {
	sync.Mutex
	servers map[string]bool // false: it was good
}

// FromPool returns the URI of a shared server of the kind ("mongo", "redis"), or ""
// when there is none. Other test binaries use the server at the same time: the caller
// keeps to databases of its own. ready asks, each time, whether the server answers and
// is the one that was started: another program may have got its port meanwhile. host is
// the second word of the file, "" when there is none.
func FromPool(kind string, ready func(uri, host string) error) string {
	// Go keeps a result under the variables that were read with os.Getenv. Shared
	// servers may have other options than our own, and an image may be a new one.
	_, _ = os.Getenv(ServersEnv), os.Getenv(dockerEnv)
	if err := useServers(poolDir()); err != nil {
		fmt.Fprintf(os.Stderr, "dockertool: the shared servers are passed over, their use cannot be noted: %v\n", err)
		return ""
	}
	waitForStart(kind)
	files, err := filepath.Glob(filepath.Join(poolDir(), "*."+kind))
	if poolDir() == "" || err != nil {
		return ""
	}
	for _, name := range files {
		raw, err := os.ReadFile(name) //nolint:gosec // the folder the test run was given
		if err != nil {
			continue
		}
		uri, host, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
		if uri != "" && answers(name, uri, host, ready) {
			return uri
		}
	}
	return ""
}

// OnlyShared is an error when this run has servers of its own, as in CI: a test that did not
// get the shared one fails and says why, it starts no container. Else it is nil: a server of
// the machine may have ended since make looked, and the package may start its own.
func OnlyShared(kind string, why error) error {
	if poolDir() == "" || !there(filepath.Join(poolDir(), countFile)) {
		return nil
	}
	if why == nil {
		why = errors.New("it did not start or does not answer, see the lines of with-test-servers in the log")
	}
	return fmt.Errorf("no shared %s, and a run with servers of its own starts no other: %w", kind, why)
}

// startLimit is longer than with-test-servers.sh waits for a server, 120 s.
const startLimit = 130 * time.Second

// waitForStart waits while the script is still starting a server of the kind: a test
// that did not would start one more.
func waitForStart(kind string) {
	for poolDir() != "" && starting(kind) {
		time.Sleep(200 * time.Millisecond)
	}
}

// starting says that a server has neither its address nor a file .failed yet. After
// startLimit it counts no more: the script was killed.
func starting(kind string) bool {
	marks, err := filepath.Glob(filepath.Join(poolDir(), "*."+kind+".starting"))
	if err != nil {
		return false
	}
	for _, mark := range marks {
		info, err := os.Stat(mark)
		name := strings.TrimSuffix(mark, ".starting")
		if err == nil && utc.Now().Sub(info.ModTime()) < startLimit && !there(name) && !there(name+".failed") {
			return true
		}
	}
	return false
}

func there(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// poolDir is not read with os.Getenv, for it is another one in every CI run: which
// server a test took says nothing about its result.
func poolDir() string {
	dir, _ := syscall.Getenv(PoolEnv)
	return dir
}

func answers(name, uri, host string, ready func(uri, host string) error) bool {
	dead.Lock()
	defer dead.Unlock()
	key := name + " " + uri + " " + host
	is, known := dead.servers[key]
	if is {
		return false
	}
	err := ready(uri, host)
	if err != nil && known {
		err = ready(uri, host)
	}
	if dead.servers == nil {
		dead.servers = map[string]bool{}
	}
	dead.servers[key] = err != nil
	if err == nil {
		return true
	}
	fmt.Fprintf(os.Stderr, "dockertool: the shared server of %s is passed over: %v\n", name, err)
	return false
}

// Number returns a number from 1 to last that no other user of the pool has, or 0 when
// all are taken. It is the caller's while lease is open, so a test binary that is
// killed gives it back. An error says that no number could be asked for: waiting does not help.
func Number(kind string, last int) (n int, lease *os.File, err error) {
	for n = 1; n <= last; n++ {
		f, err := Lock(kind + "-" + strconv.Itoa(n) + ".taken")
		if err != nil {
			return 0, nil, err
		}
		if f != nil {
			return n, f, nil
		}
	}
	return 0, nil, nil
}

// Lock takes the lock of that name in the folder of the pool. It is the caller's until the
// file is closed or the process ends, also by a kill. nil without an error: another has it.
func Lock(name string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(poolDir(), name), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the folder the test run was given
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
	if err == nil {
		return f, nil
	}
	_ = f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	return nil, err
}
