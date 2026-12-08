// Package dockermongo provides a MongoDB test container for integration testing.
package dockermongo

import (
	"context"
	"fmt"
	"sync"
	"testing"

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

// Start launches a MongoDB container for integration testing.
func Start() (*Container, error) {
	pool, err := dockertest.NewPool("")
	if err != nil {
		return nil, fmt.Errorf("dockermongo: new pool: %w", err)
	}

	resource, err := pool.Run("mongo", "7", nil)
	if err != nil {
		return nil, fmt.Errorf("dockermongo: run: %w", err)
	}

	uri := fmt.Sprintf("mongodb://localhost:%s", resource.GetPort("27017/tcp"))

	if err := pool.Retry(func() error {
		client, connectErr := mongo.Connect(options.Client().ApplyURI(uri))
		if connectErr != nil {
			return connectErr
		}
		defer func() { _ = client.Disconnect(context.Background()) }()
		return client.Ping(context.Background(), nil)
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
