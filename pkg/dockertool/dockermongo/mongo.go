// Package dockermongo provides a MongoDB test container for integration testing.
package dockermongo

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
)

// Container holds a running MongoDB test container.
type Container struct {
	URI      string
	Pool     *dockertest.Pool
	Resource *dockertest.Resource
}

const (
	// startWait bounds how long Start waits for Mongo to answer, spread
	// over startTries containers.
	startWait  = 3 * time.Minute
	startTries = 3
	// containerLifetime is when Docker removes a container nobody stopped
	// (seconds); longer than a test binary's default 10-minute timeout.
	containerLifetime = 15 * 60
)

// Start launches a MongoDB container for integration testing.
//
// It tries up to startTries containers. Docker Desktop sometimes hands a
// new container a host port that still forwards to another, just-removed
// container (seen: the Mongo driver reading a Redis reply, "length of read
// message too large"); waiting on that port never helps, a new container
// with a new port does.
func Start() (*Container, error) {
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
	var lastErr error
	for range startTries {
		c, err := startOne(pool)
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// startOne runs one container and waits for it to answer as Mongo.
func startOne(pool *dockertest.Pool) (*Container, error) {
	resource, err := pool.Run("mongo", "7", nil)
	if err != nil {
		return nil, fmt.Errorf("dockermongo: run: %w", err)
	}
	// Docker removes the container by itself after this long, so a test
	// binary that is killed (timeout, ^C) does not leave a Mongo running.
	if err := resource.Expire(containerLifetime); err != nil {
		_ = pool.Purge(resource)
		return nil, fmt.Errorf("dockermongo: expire: %w", err)
	}
	// 127.0.0.1, not localhost: Docker publishes the port on IPv4 only.
	uri := fmt.Sprintf("mongodb://127.0.0.1:%s", resource.GetPort("27017/tcp"))
	if err := pool.Retry(func() error {
		client, connectErr := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(2 * time.Second))
		if connectErr != nil {
			return connectErr
		}
		defer func() { _ = client.Disconnect(context.Background()) }()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.Ping(ctx, nil)
	}); err != nil {
		_ = pool.Purge(resource)
		return nil, fmt.Errorf("dockermongo: connect: %w", err)
	}
	return &Container{URI: uri, Pool: pool, Resource: resource}, nil
}

// Stop purges the MongoDB container.
func (c *Container) Stop() error {
	return c.Pool.Purge(c.Resource)
}

// shared is one MongoDB container per test binary, started by the first
// test that needs it (HERO-291). A package whose TestMain started Mongo
// for every test skipped all its tests without Docker, pure unit tests
// included; with SharedSession only the tests that touch Mongo skip.
var shared struct {
	once     sync.Once
	c        *Container
	err      error
	mu       sync.Mutex
	sessions map[string]*mg.Session
}

// SharedSession returns a connected session on database db of the shared
// container, starting it on first use. Without Docker the test is skipped;
// a container that does not start fails the test.
func SharedSession(t testing.TB, db string) *mg.Session {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	shared.once.Do(func() { shared.c, shared.err = Start() })
	if shared.err != nil {
		t.Fatalf("start mongo container: %v", shared.err)
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if s, ok := shared.sessions[db]; ok {
		return s
	}
	s := mg.NewSessionBuilder(shared.c.URI, db)
	if err := s.Connect(context.Background()); err != nil {
		t.Fatalf("connect mongo: %v", err)
	}
	if shared.sessions == nil {
		shared.sessions = map[string]*mg.Session{}
	}
	shared.sessions[db] = s
	return s
}

// SharedURI is the shared container's URI, for tests that make their own
// client; the same start-on-first-use and skip rules as SharedSession.
func SharedURI(t testing.TB) string {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	shared.once.Do(func() { shared.c, shared.err = Start() })
	if shared.err != nil {
		t.Fatalf("start mongo container: %v", shared.err)
	}
	return shared.c.URI
}

// StopShared removes the shared container if a test started it; call it
// from TestMain after m.Run.
func StopShared() {
	if shared.c != nil {
		_ = shared.c.Stop()
	}
}
