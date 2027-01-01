// Package dockertool provides utilities for managing Docker containers in tests.
package dockertool

import (
	"context"

	"github.com/ory/dockertest/v3"
)

// Container defines the interface for managing a Docker container lifecycle.
type Container interface {
	Start(ctx context.Context, pool *dockertest.Pool) error
	WaitReady(ctx context.Context) error
	Stop(ctx context.Context) error
	DSN() string
	Name() string
	DockerContainer() *dockertest.Resource
}
