package dockertool

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"

	"iamhero.dev/pkg/utc"
)

// Label marks the containers of our tests; `make docker-sweep` removes the
// old ones by it.
const Label = "iamhero.test"

// Run starts a test container that Docker removes, with its volumes, as soon
// as it stops. Without that a container whose test binary was killed stays
// stopped for ever, and each one costs memory: the daemon walks the image of
// every container, stopped or not, whenever Docker Desktop reads the list. A
// few dozen of them let a full test run fill the daemon's memory and take
// Docker down.
//
// dataDirs are where the server keeps its files. With TEST_DATA_IN_MEMORY=1
// they live in memory: CI sets it, its Docker is on a slow disk and each index
// a test makes waits for that disk. Off by default, a MongoDB takes about
// 300 MB this way and a developer's Docker may not have that for all of them.
//
// It also ends by itself after half an hour and has a memory limit (server.go).
// The container it returns runs and has a host port for each port of its image.
func Run(pool *dockertest.Pool, repository, tag string, dataDirs ...string) (*dockertest.Resource, error) {
	return runOptions(pool, &dockertest.RunOptions{Repository: repository, Tag: tag}, dataDirs...)
}

// RunWith is Run with more options for the server, such as "--replSet", "rs0".
func RunWith(pool *dockertest.Pool, repository, tag string, args []string, dataDirs ...string) (*dockertest.Resource, error) {
	return runOptions(pool, &dockertest.RunOptions{Repository: repository, Tag: tag, Cmd: args}, dataDirs...)
}

func runOptions(pool *dockertest.Pool, opts *dockertest.RunOptions, dataDirs ...string) (*dockertest.Resource, error) {
	s, err := bounded(opts)
	if err != nil {
		return nil, err
	}
	if opts.Repository == "mongo" {
		if err = takeSlot(slotDir(), slotWait); err != nil {
			return nil, err
		}
	}
	r, err := start(pool, opts, hostConfig(s, dataDirs))
	if err != nil {
		return nil, whyGone(err)
	}
	return withPorts(pool, r, opts)
}

// start starts a container, on another host port when the one that Docker picked
// is taken.
func start(pool *dockertest.Pool, opts *dockertest.RunOptions, host ...func(*docker.HostConfig)) (r *dockertest.Resource, err error) {
	err = retryPort(func(again bool) (err error) {
		if again {
			if opts.PortBindings, err = freePorts(pool, opts); err != nil {
				return err
			}
		}
		r, err = pool.RunWithOptions(opts, host...)
		return err
	})
	return r, err
}

// withPorts returns the container once it has its ports, or removes it.
func withPorts(pool *dockertest.Pool, r *dockertest.Resource, opts *dockertest.RunOptions) (*dockertest.Resource, error) {
	if err := waitPorts(pool, r); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: %s:%s: %w", ErrRunContainer, opts.Repository, opts.Tag, err), Purge(pool, r))
	}
	return r, nil
}

// retryPort runs try up to three times while the port that Docker picked is
// taken: another container got it at the same moment. again is true after the
// first try.
func retryPort(try func(again bool) error) (err error) {
	for i := range 3 {
		if err = try(i > 0); err == nil || !portTaken(err) {
			return err
		}
	}
	return err
}

// portTaken knows both messages: a program has the port, or a container has it.
func portTaken(err error) bool {
	return strings.Contains(err.Error(), "address already in use") || strings.Contains(err.Error(), "port is already allocated")
}

// freePorts picks a free host port for each port of the image. Docker takes the
// next one in a row, and it does not see the ports of another Docker on the same
// machine (one for each CI runner): several tries in a row then hit ports that
// the other one has.
func freePorts(pool *dockertest.Pool, opts *dockertest.RunOptions) (map[docker.Port][]docker.PortBinding, error) {
	image, err := pool.Client.InspectImage(opts.Repository + ":" + opts.Tag)
	if err != nil {
		return nil, fmt.Errorf("ports of the image %s:%s: %w", opts.Repository, opts.Tag, err)
	}
	out := make(map[docker.Port][]docker.PortBinding, len(image.Config.ExposedPorts))
	for port := range image.Config.ExposedPorts {
		l, err := net.Listen("tcp", ":0") //nolint:gosec,noctx // all addresses, as Docker binds it; closed at once
		if err != nil {
			return nil, fmt.Errorf("find a free port: %w", err)
		}
		_, free, err := net.SplitHostPort(l.Addr().String())
		if err = errors.Join(err, l.Close()); err != nil {
			return nil, fmt.Errorf("find a free port: %w", err)
		}
		out[port] = []docker.PortBinding{{HostPort: free}}
	}
	return out, nil
}

// firstToGo is the OOM score of a test container. When the machine of Docker
// has no memory left, the kernel then ends a test and not somebody's work that
// shares it, such as the agent of a hosted session (score 0). A test can be run
// again. scripts and the browser check of internal/runnercli use the same number.
const firstToGo = 500

// whyGone explains the answer to a question about a container that Docker has
// removed already, as it does with one of ours that stopped.
func whyGone(err error) error {
	var gone *docker.NoSuchContainer
	if errors.As(err, &gone) {
		return fmt.Errorf("the container stopped right after its start and has no port: %w", err)
	}
	return err
}

// portWait is how long Docker may take to give a running container its ports.
// dockermongo tries three containers, and a test must hear of it within 15 s.
const portWait = 3 * time.Second

// waitPorts makes sure that GetPort has an answer for each port of the image.
// dockertest also returns a container that has none, such as one that stopped
// right after its start. The address made from it had no port, so the client
// tried its default one on this machine for minutes.
func waitPorts(pool *dockertest.Pool, r *dockertest.Resource) error {
	for end := utc.Now().Add(portWait); ; time.Sleep(100 * time.Millisecond) {
		if s := r.Container.State; !s.Running {
			return fmt.Errorf("the container stopped right after its start and has no port: exit code %d, out of memory: %t %s", s.ExitCode, s.OOMKilled, s.Error)
		}
		missing := ""
		for port := range r.Container.Config.ExposedPorts {
			if r.GetPort(string(port)) == "" {
				missing = string(port)
			}
		}
		if missing == "" {
			return nil
		}
		if utc.Now().After(end) {
			return fmt.Errorf("docker gave port %s of the container no host port within %v", missing, portWait)
		}
		c, err := pool.Client.InspectContainer(r.Container.ID)
		if err != nil {
			return fmt.Errorf("no host port for %s: %w", missing, whyGone(err))
		}
		r.Container = c
	}
}

// Purge removes a container made by Run. One that Docker has already removed,
// or is removing now, is not an error.
func Purge(pool *dockertest.Pool, r *dockertest.Resource) error {
	err := pool.Purge(r)
	var gone *docker.NoSuchContainer
	var api *docker.Error
	if err == nil || errors.As(err, &gone) || (errors.As(err, &api) && api.Status == http.StatusConflict) {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrPoolPurge, err)
}
