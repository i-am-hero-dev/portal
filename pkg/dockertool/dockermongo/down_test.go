package dockermongo

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockerredis"
)

// A test that needs a container says that Docker is down, and says it soon.
func TestStart_DockerIsDown(t *testing.T) {
	t.Setenv(dockertool.PoolEnv, "")
	t.Setenv("DOCKER_HOST", "unix:///nonexistent/docker.sock")
	withoutIdle(t)
	start := time.Now()
	_, err := Start()
	require.ErrorIs(t, err, dockertool.ErrDockerDown)
	_, err = dockerredis.Start()
	require.ErrorIs(t, err, dockertool.ErrDockerDown)
	require.Less(t, time.Since(start), 15*time.Second)
	t.Log(err)
}

// In a run with servers of its own a test without the shared MongoDB fails and says why: with
// a Docker that answers it would start a container.
func TestStart_NoContainerInARunWithServers(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"count", "1.mongo.starting", "1.mongo.failed"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	t.Setenv(dockertool.PoolEnv, dir)
	t.Setenv("DOCKER_HOST", "unix:///nonexistent/docker.sock")
	withoutIdle(t)
	_, err := Start()
	require.ErrorContains(t, err, "no shared mongo, and a run with servers of its own starts no other")
}

// withoutIdle puts the servers of the tests before aside, Start would take one of them. The
// tests after get them back: removing them takes longer than all that this test measures.
func withoutIdle(t *testing.T) {
	t.Helper()
	idle.mu.Lock()
	defer idle.mu.Unlock()
	aside := idle.free
	idle.free = nil
	t.Cleanup(func() {
		idle.mu.Lock()
		defer idle.mu.Unlock()
		idle.free = append(idle.free, aside...)
	})
}

// failures keeps what a test would fail with.
type failures struct {
	testing.TB
	said []string
}

func (f *failures) Errorf(format string, args ...any) {
	f.said = append(f.said, fmt.Sprintf(format, args...))
}

// A server that cannot be removed stays and is told: by its test when it could not be emptied,
// and in the error of its start when it did not answer.
func TestGiveBackEmpty_SaysThatTheServerStays(t *testing.T) {
	pool, err := dockertest.NewPool("unix:///nonexistent/docker.sock")
	require.NoError(t, err)
	seen := &failures{TB: t}
	giveBackEmpty(seen, &Container{URI: "no address", Pool: pool, Resource: &dockertest.Resource{Container: &docker.Container{ID: "a1"}}})
	require.Len(t, seen.said, 1)
	require.Contains(t, seen.said[0], "a test server is left behind: "+dockertool.ErrPoolPurge.Error())

	pool.MaxWait = time.Millisecond
	_, err = await(pool, &dockertest.Resource{Container: &docker.Container{ID: "a2", Config: &docker.Config{}}}, "no address")
	require.ErrorContains(t, err, "dockermongo: connect:")
	require.ErrorIs(t, err, dockertool.ErrPoolPurge)
}
