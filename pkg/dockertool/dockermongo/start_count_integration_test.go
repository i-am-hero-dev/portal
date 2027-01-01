//go:build night

package dockermongo

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// silent is the address of a server that takes connections and never answers.
func silent(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed at the end of the test
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

// The time that a dead shared server costs is in the count, once, with that of the start
// of an own one, however many containers that takes.
func TestStart_CountsTheWholeWait(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://"+silent(t)+"\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)
	for c := takeIdle(); c != nil; c = takeIdle() { // of the tests before, it would be taken first
		require.NoError(t, c.remove())
	}
	var took time.Duration
	counted := dockertool.Counted(t, "mongo", func() {
		begin := utc.Now()
		c, err := Start()
		took = utc.Now().Sub(begin)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, c.Stop()) })
		require.NotNil(t, c.Resource, "a container of its own")
	})
	require.Greater(t, took, 2*time.Second, "the dead one was asked")
	require.InDelta(t, took.Milliseconds(), counted, 300)
}

// Docker cannot even be asked: the time that the dead shared server took is in the count.
func TestStart_CountsAWaitThatEndsWithAnError(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://"+silent(t)+"\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)
	t.Setenv("DOCKER_HOST", "no such address://")
	t.Setenv("DOCKER_URL", "no such address://")
	for c := takeIdle(); c != nil; c = takeIdle() {
		require.NoError(t, c.remove())
	}
	var took time.Duration
	counted := dockertool.Counted(t, "mongo", func() {
		begin := utc.Now()
		_, err := Start()
		took = utc.Now().Sub(begin)
		require.ErrorContains(t, err, "new pool")
	})
	require.Greater(t, took, 2*time.Second, "the dead one was asked")
	require.InDelta(t, took.Milliseconds(), counted, 300)
}

// The first container does not answer, Docker takes half a second to say that it is well,
// and the second one answers.
func TestStart_CountsTheTimeBetweenTwoTries(t *testing.T) {
	docker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(500 * time.Millisecond) }))
	t.Cleanup(docker.Close)
	t.Setenv(dockertool.PoolEnv, "")
	t.Setenv("DOCKER_HOST", docker.URL) // it goes before DOCKER_URL
	t.Setenv("DOCKER_CERT_PATH", "")
	for c := takeIdle(); c != nil; c = takeIdle() {
		require.NoError(t, c.remove())
	}
	tries := 0
	try = func(*dockertest.Pool) (*Container, error) {
		if tries++; tries == 1 {
			return nil, errors.New("no answer to the ping")
		}
		return &Container{}, nil
	}
	t.Cleanup(func() { try = startOne })
	var took time.Duration
	counted := dockertool.Counted(t, "mongo", func() {
		begin := utc.Now()
		_, err := Start()
		took = utc.Now().Sub(begin)
		require.NoError(t, err)
	})
	require.Equal(t, 2, tries)
	require.GreaterOrEqual(t, took, time.Second, "asked before the first try and after it")
	require.InDelta(t, took.Milliseconds(), counted, 300)
}

// The second test of a package asks whether its server is still there. The server answers,
// but slowly.
func TestShared_CountsASlowAnswer(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	StopShared()
	t.Setenv(dockertool.PoolEnv, "")
	server, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, server.Stop()) })
	for c := takeIdle(); c != nil; c = takeIdle() {
		require.NoError(t, c.remove())
	}
	var delay atomic.Int64
	address, _ := forward(t, func() string {
		time.Sleep(time.Duration(delay.Load()))
		return hostPort(server)
	})
	usePool(t, address, server)
	t.Cleanup(StopShared)
	uri := SharedURI(t)

	delay.Store(int64(time.Second))
	var took time.Duration
	counted := dockertool.Counted(t, "mongo", func() {
		begin := utc.Now()
		require.Equal(t, uri, SharedURI(t), "the same server")
		took = utc.Now().Sub(begin)
	})
	require.GreaterOrEqual(t, took, time.Second)
	require.InDelta(t, took.Milliseconds(), counted, 300)
}

// The server of the package does not answer any more: both questions and the start of a new
// container are in the count, each once.
func TestShared_CountsTheProbesOfADeadServer(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	StopShared()
	t.Setenv(dockertool.PoolEnv, "")
	for c := takeIdle(); c != nil; c = takeIdle() {
		require.NoError(t, c.remove())
	}
	shared.c = &Container{URI: "mongodb://" + silent(t), shared: true, host: "iamhero-0123", prefix: newPrefix()}
	t.Cleanup(StopShared)
	var took time.Duration
	counted := dockertool.Counted(t, "mongo", func() {
		begin := utc.Now()
		sharedContainer(t)
		took = utc.Now().Sub(begin)
	})
	require.False(t, shared.c.shared, "a container of its own")
	require.Greater(t, took, 6*time.Second, "asked twice, 3 s each")
	require.InDelta(t, took.Milliseconds(), counted, 300)
}
