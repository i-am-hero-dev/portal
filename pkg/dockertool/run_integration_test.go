//go:build night

package dockertool

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// runNoted is Run for the tests of Run itself, which nobody else counts the wait of.
func runNoted(pool *dockertest.Pool, repository, tag string, dataDirs ...string) (*dockertest.Resource, error) {
	defer Waited(repository, utc.Now())
	return Run(pool, repository, tag, dataDirs...)
}

// A container that stops by itself (its test binary was killed) leaves
// nothing behind: no container and no volume.
func TestRun_StoppedContainerIsRemovedWithItsVolumes(t *testing.T) {
	t.Parallel()
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	r, err := runNoted(pool, "redis", "7-alpine")
	require.NoError(t, err)
	t.Cleanup(func() { _ = Purge(pool, r) })
	require.Equal(t, "1", r.Container.Config.Labels[Label])
	require.Equal(t, firstToGo, r.Container.HostConfig.OomScoreAdj, "the kernel ends a test before an agent")
	require.Len(t, r.Container.Mounts, 1, "redis has one unnamed volume")
	volume := r.Container.Mounts[0].Name

	require.NoError(t, pool.Client.KillContainer(docker.KillContainerOptions{ID: r.Container.ID}))
	require.Eventually(t, func() bool {
		_, inspectErr := pool.Client.InspectContainer(r.Container.ID)
		var gone *docker.NoSuchContainer
		return errors.As(inspectErr, &gone)
	}, 20*time.Second, 100*time.Millisecond)
	// Before Purge, which would hide that Docker does not remove it.
	require.NoError(t, volumeGone(t.Context(), pool.Client.InspectVolume, volume, 20*time.Second, 100*time.Millisecond))

	require.NoError(t, Purge(pool, r), "removing it again is not an error")
}

// A test binary that was killed at once, before it could remove or stop
// anything: its container ends by itself. The binary starts itself for that.
func TestRun_EndsAfterItsTestWasKilled(t *testing.T) {
	t.Parallel()
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	if os.Getenv("DOCKERTOOL_TO_BE_KILLED") != "" {
		lifetime = 25 // also a busy Docker, with the other tests beside it, starts it and finds its port in that time
		r, startErr := runNoted(pool, "redis", "7-alpine")
		require.NoError(t, startErr)
		fmt.Println("container", r.Container.ID)
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$") //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), "DOCKERTOOL_TO_BE_KILLED=1")
	out, err := cmd.Output()
	require.ErrorContains(t, err, "killed")
	_, id, found := strings.Cut(strings.TrimSpace(string(out)), "container ")
	require.True(t, found, string(out))
	c, err := pool.Client.InspectContainer(id)
	require.NoError(t, err, "it runs after the test is gone")
	require.True(t, c.State.Running)
	require.Eventually(t, func() bool {
		_, err := pool.Client.InspectContainer(id)
		var gone *docker.NoSuchContainer
		return errors.As(err, &gone)
	}, 50*time.Second, 200*time.Millisecond)
}

func TestRun_Limits(t *testing.T) {
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	// CI keeps the data in memory, which counts too: 1 GB more.
	for value, mb := range map[string]int64{"": 512, "1": 1536} {
		t.Setenv("TEST_DATA_IN_MEMORY", value)
		r, startErr := runNoted(pool, "mongo", "7", "/data/db")
		require.NoError(t, startErr)
		t.Cleanup(func() { _ = Purge(pool, r) })
		require.Equal(t, mb<<20, r.Container.HostConfig.Memory, "TEST_DATA_IN_MEMORY=%q", value)
		require.Equal(t, r.Container.HostConfig.Memory, r.Container.HostConfig.MemorySwap, "no swap")
		require.Equal(t, []string{"timeout", "-k", "10", "1800"}, r.Container.Config.Entrypoint)
		require.Contains(t, strings.Join(r.Container.Config.Cmd, " "), "mongod --wiredTigerCacheSizeGB 0.25 --setParameter ttlMonitorEnabled=false")
	}

	_, err = runNoted(pool, "acme/database", "1")
	require.ErrorContains(t, err, "no command and memory limit")
}

func TestRun_DataInMemory(t *testing.T) {
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	for value, volumes := range map[string]int{"": 1, "1": 0} {
		t.Setenv("TEST_DATA_IN_MEMORY", value)
		r, err := runNoted(pool, "redis", "7-alpine", "/data")
		require.NoError(t, err)
		t.Cleanup(func() { _ = Purge(pool, r) })
		require.Len(t, r.Container.HostConfig.Tmpfs, 1-volumes, "TEST_DATA_IN_MEMORY=%q", value)
		require.EqualValues(t, (128+(1-volumes)*inMemoryMB)<<20, r.Container.HostConfig.Memory, "the data counts too")
		require.Len(t, r.Container.Mounts, volumes, "no volume on disk when the data is in memory")
	}
}

// A test must hear at once that its container has no port, and why. It used to
// try the client's default port for three minutes.
func TestRun_ContainerWithoutAPort(t *testing.T) {
	t.Parallel()
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	opts := &dockertest.RunOptions{Repository: "redis", Tag: "7-alpine", Labels: labels(), Cmd: []string{"sh", "-c", "exit 3"}}
	begin := utc.Now()
	started, err := start(pool, opts) // Docker keeps this one after it stopped
	Waited("redis", begin)
	require.NoError(t, err)
	t.Cleanup(func() { _ = Purge(pool, started) })
	_, err = pool.Client.WaitContainer(started.Container.ID)
	require.NoError(t, err)
	started.Container, err = pool.Client.InspectContainer(started.Container.ID)
	require.NoError(t, err)

	r, err := withPorts(pool, started, opts)
	require.ErrorContains(t, err, "stopped right after its start and has no port: exit code 3")
	require.Nil(t, r)
	_, err = pool.Client.InspectContainer(started.Container.ID)
	var gone *docker.NoSuchContainer
	require.ErrorAs(t, err, &gone, "nothing is left behind")

	started.Container.State.Running = true // as Docker told before it removed the container
	r, err = withPorts(pool, started, opts)
	require.ErrorContains(t, err, "stopped right after its start and has no port")
	gone = nil
	require.ErrorAs(t, err, &gone, "the reason is that Docker does not know it any more")
	require.Nil(t, r)
}

func TestWaitPorts(t *testing.T) {
	t.Parallel()
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	r, err := runNoted(pool, "redis", "7-alpine")
	require.NoError(t, err)
	t.Cleanup(func() { _ = Purge(pool, r) })
	port := r.GetPort("6379/tcp")
	require.NotEmpty(t, port)
	r.Container.NetworkSettings.Ports = nil // as if Docker had answered too early
	require.NoError(t, waitPorts(pool, r))
	require.Equal(t, port, r.GetPort("6379/tcp"))

	begin := utc.Now()
	unpublished, err := pool.RunWithOptions(&dockertest.RunOptions{Repository: "redis", Tag: "7-alpine", Labels: labels()},
		func(hc *docker.HostConfig) { hc.PublishAllPorts, hc.AutoRemove = false, true })
	if err == nil {
		t.Cleanup(func() { _ = Purge(pool, unpublished) })
		err = waitPorts(pool, unpublished)
	}
	Waited("redis", begin)
	require.ErrorContains(t, err, "6379/tcp")
}

// The next try after a taken port gets one that is free here, not the one after
// it: another Docker on this machine may have a whole row of them.
func TestRun_TakenPort(t *testing.T) {
	t.Parallel()
	SkipIfUnavailable(t)
	pool, err := dockertest.NewPool("")
	require.NoError(t, err)
	l, err := net.Listen("tcp", ":0") //nolint:gosec // all addresses, as Docker binds it
	require.NoError(t, err)
	defer l.Close()
	_, taken, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	opts := &dockertest.RunOptions{Repository: "redis", Tag: "7-alpine", PortBindings: map[docker.Port][]docker.PortBinding{"6379/tcp": {{HostPort: taken}}}}

	begin := utc.Now()
	r, err := runOptions(pool, opts, "/data")
	Waited("redis", begin)
	require.NoError(t, err)
	t.Cleanup(func() { _ = Purge(pool, r) })
	require.NotEqual(t, taken, r.GetPort("6379/tcp"))
	require.Equal(t, opts.PortBindings["6379/tcp"][0].HostPort, r.GetPort("6379/tcp"))
	c, err := net.Dial("tcp", "127.0.0.1:"+r.GetPort("6379/tcp"))
	require.NoError(t, err)
	require.NoError(t, c.Close())
}
