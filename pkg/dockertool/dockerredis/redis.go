// Package dockerredis provides a Redis test container for integration testing.
package dockerredis

import (
	"context"
	"fmt"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/redis/go-redis/v9"
)

// Container holds a running Redis test container.
type Container struct {
	URI      string
	Pool     *dockertest.Pool
	Resource *dockertest.Resource
}

// Start launches a Redis container for integration testing.
func Start() (*Container, error) {
	pool, err := dockertest.NewPool("")
	if err != nil {
		return nil, fmt.Errorf("dockerredis: new pool: %w", err)
	}

	resource, err := pool.Run("redis", "7-alpine", nil)
	if err != nil {
		return nil, fmt.Errorf("dockerredis: run: %w", err)
	}

	// As in dockermongo: Docker removes a container nobody stopped, and the
	// wait is long enough for a machine running many test packages at once.
	if err := resource.Expire(15 * 60); err != nil {
		_ = pool.Purge(resource)
		return nil, fmt.Errorf("dockerredis: expire: %w", err)
	}
	uri := fmt.Sprintf("redis://127.0.0.1:%s", resource.GetPort("6379/tcp"))

	pool.MaxWait = 3 * time.Minute
	if err := pool.Retry(func() error {
		opts, parseErr := redis.ParseURL(uri)
		if parseErr != nil {
			return parseErr
		}
		client := redis.NewClient(opts)
		defer func() { _ = client.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.Ping(ctx).Err()
	}); err != nil {
		_ = pool.Purge(resource)
		return nil, fmt.Errorf("dockerredis: connect: %w", err)
	}

	return &Container{URI: uri, Pool: pool, Resource: resource}, nil
}

// Stop purges the Redis container.
func (c *Container) Stop() error {
	return c.Pool.Purge(c.Resource)
}
