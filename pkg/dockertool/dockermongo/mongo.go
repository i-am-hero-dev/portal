// Package dockermongo provides a MongoDB test container for integration testing.
package dockermongo

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/ory/dockertest/v3"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// Container holds a running MongoDB test container.
type Container struct {
	URI      string
	Pool     *dockertest.Pool
	Resource *dockertest.Resource

	stopped atomic.Bool
	prefix  string // of the names of its databases, see Session
	shared  bool   // the server is there for all tests, only the databases are ours
	host    string // the name of its server, see isServer
}

const (
	// startWait bounds how long Start waits for Mongo to answer, spread
	// over startTries containers.
	startWait  = 3 * time.Minute
	startTries = 3
	// opTimeout is in the URI, so it holds for every client of a test:
	// mg.Session gives an operation 1 s, too little for a server that has
	// just started on a machine where another session runs its tests too.
	opTimeout = 15 * time.Second
)

// Start launches a MongoDB container for integration testing, or hands out
// an emptied one of an earlier test of the package (see Main), or a part of the
// server that is there for all tests (see dockertool.PoolEnv): open its databases
// with Session, other tests use the same names. In a run with shared servers of its own it
// never launches one (dockertool.OnlyShared).
//
// It tries up to startTries containers. Docker Desktop sometimes hands a
// new container a host port that still forwards to another, just-removed
// container (seen: the Mongo driver reading a Redis reply, "length of read
// message too large"); waiting on that port never helps, a new container
// with a new port does.
func Start() (*Container, error) {
	defer dockertool.Waited("mongo", utc.Now())
	if c := takeIdle(); c != nil {
		return c, nil
	}
	if c := fromPool(); c != nil {
		return c, nil
	}
	if err := dockertool.OnlyShared("mongo", nil); err != nil {
		return nil, fmt.Errorf("dockermongo: %w", err)
	}
	pool, err := dockertest.NewPool("")
	if err != nil {
		return nil, fmt.Errorf("dockermongo: new pool: %w", err)
	}
	// Under load (go test runs packages in parallel, each starting its own
	// containers) Mongo can take a while to answer. Each ping is short: on a
	// server that is not up yet it would otherwise wait the driver's 30 s
	// server selection, leaving room for two tries in dockertest's default
	// one-minute wait — the tests failed at exactly 60 s.
	pool.MaxWait = startWait / startTries
	if err = dockertool.Answers(pool); err != nil {
		return nil, fmt.Errorf("dockermongo: %w", err)
	}
	return tries(pool, try)
}

// tries asks one for a container up to startTries times.
func tries(pool *dockertest.Pool, one func(*dockertest.Pool) (*Container, error)) (*Container, error) {
	var lastErr error
	for range startTries {
		c, err := one(pool)
		if err == nil {
			return c, nil
		}
		if lastErr = dockertool.Explain(pool, err); errors.Is(lastErr, dockertool.ErrDockerDown) {
			break // another try cannot help
		}
	}
	return nil, lastErr
}

// try is startOne; tests replace it.
var try = startOne

// startOne runs one container and waits until it answers.
func startOne(pool *dockertest.Pool) (*Container, error) {
	resource, err := dockertool.Run(pool, "mongo", "7", "/data/db")
	if err != nil {
		return nil, fmt.Errorf("dockermongo: run: %w", err)
	}
	// 127.0.0.1, not localhost: Docker publishes the port on IPv4 only.
	uri := fmt.Sprintf("mongodb://127.0.0.1:%s/?timeoutMS=%d", resource.GetPort("27017/tcp"), opTimeout.Milliseconds())
	return await(pool, resource, uri)
}

// await returns the container once it answers at the address: not any MongoDB, but this one.
// Otherwise it is removed.
func await(pool *dockertest.Pool, resource *dockertest.Resource, uri string) (*Container, error) {
	c := &Container{URI: uri, Pool: pool, Resource: resource, prefix: newPrefix(), host: resource.Container.Config.Hostname}
	if err := pool.Retry(func() error { return c.ready(3 * time.Second) }); err != nil {
		return nil, errors.Join(fmt.Errorf("dockermongo: connect: %w", err), dockertool.Purge(pool, resource))
	}
	return c, nil
}

// Stop ends the test's use of the container: it is purged, or in a package
// with Main emptied and kept for the next test. Of a shared server only the test's
// databases go. A second Stop does nothing.
func (c *Container) Stop() error {
	if c.stopped.Swap(true) {
		return nil
	}
	if c.shared {
		return c.dropOurs()
	}
	if giveBack(c) {
		return nil
	}
	return c.remove()
}

// remove ends a server of our own.
func (c *Container) remove() error { return dockertool.Purge(c.Pool, c.Resource) }
