package dockermongo

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// shared is one MongoDB container per test binary, started by the first
// test that needs it. A package whose TestMain started Mongo
// for every test skipped all its tests without Docker, pure unit tests
// included; with SharedSession only the tests that touch Mongo skip.
var shared struct {
	mu       sync.Mutex
	c        *Container
	err      error
	ended    []*Container // those before c, see current
	sessions map[ask]*mg.Session
	count    int                // of the databases of SharedSession
	free     map[string][]*kept // by the name of the schema, see DatabaseWith
	pack     *mg.Session        // see PackageDatabase
}

// ask is a test and the name that it gave its database.
type ask struct {
	t  testing.TB
	db string
}

// SharedSession returns a connected session on a database of the test on the shared
// container, starting it on first use. Asked again with the same t and db it returns the
// same one; another test, also a subtest, gets a new database. It is dropped when the test
// ends. Without Docker the test is skipped;
// a container that does not start fails the test.
func SharedSession(t testing.TB, db string) *mg.Session {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	c := current(t)
	key := ask{t, db}
	if s, ok := shared.sessions[key]; ok {
		return s
	}
	shared.count++
	s, database := openDatabase(t, c, fmt.Sprintf("%s_%d", db, shared.count))
	if shared.sessions == nil {
		shared.sessions = map[ask]*mg.Session{}
	}
	shared.sessions[key] = s
	t.Cleanup(func() {
		shared.mu.Lock()
		if shared.sessions[key] == s { // else it is of a later server
			delete(shared.sessions, key)
		}
		shared.mu.Unlock()
		dropAndDisconnect(t, c, s, database)
	})
	return s
}

// PackageDatabase returns the one database that the tests of a package share, on the shared
// container. The first test that asks opens it, so that the others need no Docker, and it
// ends with Main. Nothing is emptied between two tests: each works in a tenant of its own.
// Ask for it in each test, as for the others: when the server has ended since, the tests
// from there on share a new database.
func PackageDatabase(t testing.TB) *mg.Session {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	c := current(t)
	if shared.pack == nil {
		shared.pack, _ = openDatabase(t, c, newName())
	}
	return shared.pack
}

// SharedURI is the shared container's URI, for tests that make their own
// client; the same start-on-first-use and skip rules as SharedSession. Ask for it in each
// test, and take the name of the database from OwnDatabase: other test binaries may use the
// same server, and the next test may get another one.
func SharedURI(t testing.TB) string {
	t.Helper()
	return sharedContainer(t).URI
}

func sharedContainer(t testing.TB) *Container {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	return current(t)
}

// current is the shared container for one more handle; the caller has the lock. Its server
// may have ended since the last handle, and another MongoDB may have its port: then the tests from here on get a new container.
func current(t testing.TB) *Container {
	t.Helper()
	if c := shared.c; c != nil {
		begin := utc.Now()
		err := c.still()
		dockertool.Waited("mongo", begin)
		if err != nil {
			t.Logf("the server of the package is not used any more: %v", err)
			endPack()
			shared.ended = append(shared.ended, c)
			shared.c, shared.sessions, shared.free = nil, nil, nil
		}
	}
	if shared.c == nil && shared.err == nil {
		shared.c, shared.err = Start()
	}
	if shared.err != nil {
		t.Fatalf("start mongo container: %v", shared.err)
	}
	return shared.c
}

// StopShared removes the shared container if a test started it; call it
// from TestMain after m.Run. A test that asks after it gets a new one.
func StopShared() {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	endPack()
	all := shared.ended
	if shared.c != nil {
		all = append(all, shared.c)
	}
	for _, c := range all {
		if err := c.Stop(); err != nil { // it may run after all tests: none to fail
			fmt.Fprintf(os.Stderr, "dockermongo: the end of a shared test server: %v\n", err)
		}
	}
	shared.c, shared.err, shared.ended, shared.sessions, shared.free = nil, nil, nil, nil, nil
}

// endPack closes the client of PackageDatabase; the caller has the lock. The database goes
// with its server or, on one that others use too, with those of the package.
func endPack() {
	if shared.pack == nil {
		return
	}
	if err := shared.pack.Client().Disconnect(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "dockermongo: disconnect the database of the package: %v\n", err)
	}
	shared.pack = nil
}
