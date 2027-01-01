package dockerredis

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// ofRun is the folder of a run with servers of its own, as in CI, with these files. No Docker
// can be reached: a test here that starts a container fails.
func ofRun(t *testing.T, files map[string]string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "count"), nil, 0o600))
	for name, text := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	t.Setenv(dockertool.PoolEnv, dir)
	t.Setenv("DOCKER_HOST", "unix:///nonexistent/docker.sock")
	return dir
}

// server is a Redis in this process that knows the user of the shared one.
func server(t *testing.T) (s *miniredis.Miniredis, address string) {
	t.Helper()
	s = miniredis.RunT(t)
	s.RequireUserAuth("iamhero", "0123")
	return s, "redis://iamhero:0123@" + s.Addr() + "\n"
}

// Every user of the shared server has a database of its own, emptied, and a late second Stop
// leaves the next user's keys alone.
func TestStart_ADatabaseOfTheSharedServer(t *testing.T) {
	s, address := server(t)
	ofRun(t, map[string]string{"1.redis": address})
	require.NoError(t, s.DB(1).Set("left", "by a killed test"))

	first, err := Start()
	require.NoError(t, err)
	beside, err := Start()
	require.NoError(t, err)
	require.NotEqual(t, first.URI, beside.URI)
	require.Empty(t, s.DB(1).Keys())
	require.NoError(t, first.Stop())

	next, err := Start()
	require.NoError(t, err)
	require.Equal(t, first.URI, next.URI, "a given back one is free")
	require.NoError(t, ask(next.URI, func(ctx context.Context, c *redis.Client) error { return c.Set(ctx, "key", "1", 0).Err() }))
	require.NoError(t, first.Stop())
	require.Equal(t, []string{"key"}, s.DB(1).Keys())
	require.NoError(t, next.Stop())
	require.Empty(t, s.DB(1).Keys())
	require.NoError(t, beside.Stop())
}

// In a run with servers of its own a test without the shared Redis fails and says why. It
// starts no container, and its wait is counted.
func TestStart_NoContainerInARunWithServers(t *testing.T) {
	other := miniredis.RunT(t)
	other.RequireUserAuth("iamhero", "of another run")
	require.NoError(t, other.DB(1).Set("key", "theirs"))
	gone := miniredis.RunT(t)
	address := gone.Addr()
	gone.Close()
	for name, files := range map[string]map[string]string{
		"it did not start":        {"1.redis.starting": "", "1.redis.failed": ""},
		"nobody wrote an address": {},
		"it has ended":            {"1.redis": "redis://iamhero:0123@" + address},
		"another one has its port, with another password": {"1.redis": "redis://iamhero:0123@" + other.Addr()},
		"an address without a user":                       {"1.redis": "redis://" + other.Addr()},
	} {
		t.Run(name, func(t *testing.T) {
			ofRun(t, files)
			dockertool.Counted(t, "redis", func() {
				c, err := Start()
				require.Nil(t, c)
				require.ErrorContains(t, err, "no shared redis, and a run with servers of its own starts no other")
			})
			require.Equal(t, []string{"key"}, other.DB(1).Keys())
		})
	}
}

// When others have all databases a test waits for one, and not for ever. A lock that cannot
// be opened is no database in use: the test does not wait, and says why.
func TestStart_AllDatabasesAreTaken(t *testing.T) {
	was := leaseWait
	t.Cleanup(func() { leaseWait = was })
	_, address := server(t)
	dir := ofRun(t, map[string]string{"1.redis": address})
	unopenable := filepath.Join(dir, "redis-1.taken")
	require.NoError(t, os.Mkdir(unopenable, 0o700))
	leaseWait = 300 * time.Millisecond // waiting would end in "none was free"
	_, err := Start()
	require.ErrorContains(t, err, "lock a database of it: open ")
	require.ErrorContains(t, err, "is a directory")
	require.NoError(t, os.Remove(unopenable))

	var taken []*os.File
	for range databases - 1 {
		_, lease, err := dockertool.Number("redis", databases-1)
		require.NoError(t, err)
		require.NotNil(t, lease)
		taken = append(taken, lease)
	}
	t.Cleanup(func() {
		for _, lease := range taken {
			_ = lease.Close() // one is closed already
		}
	})

	_, err = Start()
	require.ErrorContains(t, err, "none of its 63 databases was free for 300ms")

	leaseWait = time.Minute
	begin := utc.Now()
	time.AfterFunc(300*time.Millisecond, func() { _ = taken[6].Close() })
	c, err := Start()
	require.NoError(t, err)
	require.Contains(t, c.URI, "/7")
	require.GreaterOrEqual(t, utc.Now().Sub(begin), 300*time.Millisecond)
	require.NoError(t, c.Stop())
}

// A server that is still starting is waited for.
func TestStart_TheSharedServerIsOnItsWay(t *testing.T) {
	_, address := server(t)
	dir := ofRun(t, map[string]string{"1.redis.starting": ""})
	time.AfterFunc(300*time.Millisecond, func() {
		_ = os.WriteFile(filepath.Join(dir, "new"), []byte(address), 0o600) // as the script: whole or not at all
		_ = os.Rename(filepath.Join(dir, "new"), filepath.Join(dir, "1.redis"))
	})
	c, err := Start()
	require.NoError(t, err)
	require.NoError(t, c.Stop())
}
