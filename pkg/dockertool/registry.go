package dockertool

import (
	"context"
	"fmt"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/ory/dockertest/v3"

	"go.uber.org/zap"
)

// ContainerRegistry manages a set of Docker containers, handling start, readiness checks, and stop.
type ContainerRegistry struct {
	sync.Mutex
	containers map[string]Container
	isStarted  bool

	pool   *dockertest.Pool
	logger *zap.Logger
}

// NewContainerRegistry creates a new ContainerRegistry with the given logger.
func NewContainerRegistry(logger *zap.Logger) *ContainerRegistry {
	return &ContainerRegistry{
		containers: make(map[string]Container),
		logger:     logger,
	}
}

// StartAndWaitReady starts all registered containers and waits until they are ready.
func (b *ContainerRegistry) StartAndWaitReady(ctx context.Context) error {
	b.Lock()
	defer b.Unlock()

	if b.isStarted {
		return nil
	}

	if err := b.start(ctx); err != nil {
		return err
	}

	if err := b.check(ctx); err != nil {
		return err
	}

	b.isStarted = true

	return nil
}

func (b *ContainerRegistry) start(ctx context.Context) error {
	pool, err := dockertest.NewPool("")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRegistryCreatePool, err)
	}

	b.pool = pool

	g, ctx := errgroup.WithContext(ctx)

	for _, container := range b.containers {
		b.logger.Debug("start container", zap.String("name", container.Name()))

		c := container

		g.Go(func() error {
			errStart := c.Start(ctx, pool)
			if errStart != nil {
				return errStart
			}

			return nil
		})
	}

	return g.Wait()
}

func (b *ContainerRegistry) check(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)

	for _, container := range b.containers {
		b.logger.Debug("check service status in container", zap.String("name", container.Name()))

		c := container

		g.Go(func() error {
			err := c.WaitReady(ctx)
			if err != nil {
				return err
			}

			return nil
		})
	}

	return g.Wait()
}

// AddContainer registers a container to be managed by the registry.
func (b *ContainerRegistry) AddContainer(container Container) *ContainerRegistry {
	b.Lock()
	defer b.Unlock()

	b.containers[container.Name()] = container

	return b
}

// Container returns the container with the given name and whether it was found.
func (b *ContainerRegistry) Container(name string) (Container, bool) {
	b.Lock()
	defer b.Unlock()

	container, ok := b.containers[name]

	return container, ok
}

// Stop stops and purges all registered containers.
func (b *ContainerRegistry) Stop(ctx context.Context) error {
	b.Lock()
	defer b.Unlock()

	g, ctx := errgroup.WithContext(ctx)

	for _, container := range b.containers {
		b.logger.Debug("stop container and purge", zap.String("name", container.Name()))

		container := container

		g.Go(func() error {
			err := container.Stop(ctx)
			if err != nil {
				return err
			}

			return nil
		})
	}

	b.isStarted = false

	return g.Wait()
}
