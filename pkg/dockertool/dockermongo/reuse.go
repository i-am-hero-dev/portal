package dockermongo

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// idle holds the containers given back by finished tests of a package that
// runs through Main.
var idle struct {
	mu   sync.Mutex
	on   bool
	free []*Container
}

// Main runs the tests of a package that calls Start in many of them, and
// lets them take turns on one MongoDB instead of each starting its own:
//
//	func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }
//
// Every test still finds only databases of its own. Starting a container per test is
// slow, and a few hundred of them in a row fill the Docker daemon's memory.
func Main(m *testing.M) int {
	reuse()
	code := m.Run()
	finish()
	return code
}

// reuse makes Stop keep containers from now on.
func reuse() {
	idle.mu.Lock()
	defer idle.mu.Unlock()
	idle.on = true
}

// finish removes the free containers and the shared one. The lock is not
// held while it does: StopShared goes through Stop, which takes it too.
func finish() {
	idle.mu.Lock()
	free := idle.free
	idle.on, idle.free = false, nil
	idle.mu.Unlock()
	for _, c := range free {
		c.end()
	}
	StopShared()
}

// takeIdle returns a free container that still runs; one that does not is removed.
func takeIdle() *Container {
	for c := popIdle(); c != nil; c = popIdle() {
		if c.still() == nil {
			return c
		}
		c.end()
	}
	return nil
}

// end removes a server that no test has. There is no test to fail when that goes wrong.
func (c *Container) end() {
	if err := c.remove(); err != nil {
		fmt.Fprintf(os.Stderr, "dockermongo: a test server is left behind: %v\n", err)
	}
}

func popIdle() *Container {
	idle.mu.Lock()
	defer idle.mu.Unlock()
	n := len(idle.free)
	if n == 0 {
		return nil
	}
	c := idle.free[n-1]
	idle.free = idle.free[:n-1]
	return c
}

// giveBackEmpty is Stop for a server of our own that has databases of other names than
// ours: all of them are dropped, at the address that Docker gave the server. One that
// cannot be emptied, or is not wanted, is removed; the test fails when it stays.
func giveBackEmpty(t testing.TB, c *Container) {
	t.Helper()
	err := onServer(c.URI, c.host, time.Minute, func(ctx context.Context, client *mongo.Client) error {
		return dropWhere(ctx, client, func(string) bool { return true })
	})
	if err != nil {
		t.Logf("a test server is removed, it could not be emptied: %v", err)
	} else if giveBack(c) {
		return
	}
	if err = c.remove(); err != nil {
		t.Errorf("a test server is left behind: %v", err)
	}
}

// giveBack drops the databases of the test and keeps the container. false: the package
// does not use Main, or they could not be dropped; the caller purges it.
func giveBack(c *Container) bool {
	idle.mu.Lock()
	defer idle.mu.Unlock()
	if !idle.on || c.dropOurs() != nil {
		return false
	}
	// A new handle: a late second Stop of the old one must not touch the
	// server while the next test has it.
	idle.free = append(idle.free, &Container{URI: c.URI, Pool: c.Pool, Resource: c.Resource, prefix: newPrefix(), host: c.host})
	return true
}
