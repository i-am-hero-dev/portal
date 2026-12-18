package dockertool

import "errors"

// Sentinel errors for dockertool operations.
var (
	// ErrPoolPurge indicates a failure when purging the Docker pool.
	ErrPoolPurge = errors.New("dockertool: pool purge")
	// ErrRunContainer indicates a failure when running a Docker container.
	ErrRunContainer = errors.New("dockertool: run container")
	// ErrRegistryCreatePool indicates a failure when creating the Docker pool.
	ErrRegistryCreatePool = errors.New("dockertool: registry. failed to create pool")
)
