// Package dockerredis provides a Redis test container for integration testing.
package dockerredis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/redis/go-redis/v9"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// Container holds a running Redis test container.
type Container struct {
	URI      string
	Pool     *dockertest.Pool
	Resource *dockertest.Resource

	stopped atomic.Bool
	lease   *os.File // of the database number on a shared server, nil for our own
}

// databases is how many a shared server has (scripts/with-test-servers.sh), 0 included,
// which nobody takes.
const databases = 64

// leaseWait is how long a test waits for a database when others have all of them.
var leaseWait = 2 * time.Minute

// Start hands out an emptied database of the server that is there for all tests (see
// dockertool.PoolEnv). Without one it launches a container, but never in a run with shared
// servers of its own (dockertool.OnlyShared). The shared server's
// address has a user of its own with a random password: another Redis that got the port
// refuses each connection.
// Published messages are not of one database: a test of them would hear others.
func Start() (*Container, error) {
	defer dockertool.Waited("redis", utc.Now())
	c, why := fromPool()
	if c != nil {
		return c, nil
	}
	if err := dockertool.OnlyShared("redis", why); err != nil {
		return nil, fmt.Errorf("dockerredis: %w", err)
	}
	pool, err := dockertest.NewPool("")
	if err != nil {
		return nil, fmt.Errorf("dockerredis: new pool: %w", err)
	}

	if err = dockertool.Answers(pool); err != nil {
		return nil, fmt.Errorf("dockerredis: %w", err)
	}
	resource, err := dockertool.Run(pool, "redis", "7-alpine")
	if err != nil {
		return nil, fmt.Errorf("dockerredis: run: %w", dockertool.Explain(pool, err))
	}

	uri := fmt.Sprintf("redis://127.0.0.1:%s", resource.GetPort("6379/tcp"))

	pool.MaxWait = 3 * time.Minute // many test packages may run at once
	err = pool.Retry(func() error {
		opts, parseErr := redis.ParseURL(uri)
		if parseErr != nil {
			return parseErr
		}
		client := redis.NewClient(opts)
		defer func() { _ = client.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.Ping(ctx).Err()
	})
	if err != nil {
		err = fmt.Errorf("dockerredis: connect: %w", dockertool.Explain(pool, err))
		return nil, errors.Join(err, dockertool.Purge(pool, resource))
	}

	return &Container{URI: uri, Pool: pool, Resource: resource}, nil
}

// fromPool returns a database of the shared server, or nil: with an error when there is a
// server and no database of it to be had.
func fromPool() (*Container, error) {
	uri := dockertool.FromPool("redis", func(uri, _ string) error {
		if opts, err := redis.ParseURL(uri); err != nil || opts.Username == "" || opts.Password == "" {
			return errors.New("its address names no user") // another Redis on the port would be emptied
		}
		return ask(uri, func(ctx context.Context, c *redis.Client) error { return c.Ping(ctx).Err() })
	})
	if uri == "" {
		return nil, nil
	}
	n, lease, err := dockertool.Number("redis", databases-1)
	for end := utc.Now().Add(leaseWait); err == nil && lease == nil; n, lease, err = dockertool.Number("redis", databases-1) {
		if !utc.Now().Before(end) {
			return nil, fmt.Errorf("none of its %d databases was free for %s", databases-1, leaseWait)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return nil, fmt.Errorf("lock a database of it: %w", err)
	}
	uri = fmt.Sprintf("%s/%d", uri, n)
	if err := ask(uri, flush); err != nil {
		return nil, errors.Join(fmt.Errorf("empty a database of it: %w", err), lease.Close())
	}
	return &Container{URI: uri, lease: lease}, nil
}

func flush(ctx context.Context, c *redis.Client) error { return c.FlushDB(ctx).Err() }

func ask(uri string, do func(context.Context, *redis.Client) error) error {
	opts, err := redis.ParseURL(uri)
	if err != nil {
		return err
	}
	client := redis.NewClient(opts)
	defer func() { _ = client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return do(ctx, client)
}

// Stop purges the Redis container, or gives the database back. A second Stop does
// nothing: another test may have the database by then.
func (c *Container) Stop() error {
	if c.stopped.Swap(true) {
		return nil
	}
	if c.lease != nil {
		// The memory of the server is for all tests.
		flushed := ask(c.URI, flush)
		return errors.Join(flushed, c.lease.Close()) // and with it the lock
	}
	return dockertool.Purge(c.Pool, c.Resource)
}
