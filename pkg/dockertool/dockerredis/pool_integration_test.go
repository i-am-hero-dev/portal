//go:build night

package dockerredis

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// A late second Stop comes when another test has the database already: its keys stay.
func TestStop_TwiceLeavesTheNextUserAlone(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	t.Setenv(dockertool.PoolEnv, "")
	server, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop()) })
	require.NoError(t, ask(server.URI, func(ctx context.Context, c *redis.Client) error {
		return c.ACLSetUser(ctx, "iamhero", "on", ">0123", "~*", "&*", "+@all").Err()
	}))
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.redis"), []byte(asIamhero(server.URI)+"\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)

	first, err := Start()
	require.NoError(t, err)
	require.Nil(t, first.Resource, "a database of the shared server")
	require.NoError(t, first.Stop())
	second, err := Start()
	require.NoError(t, err)
	require.Equal(t, first.URI, second.URI, "the same database")
	opts, err := redis.ParseURL(second.URI)
	require.NoError(t, err)
	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Set(context.Background(), "key", "1", 0).Err())
	require.NoError(t, first.Stop())
	require.Equal(t, "1", client.Get(context.Background(), "key").Val())
	require.NoError(t, second.Stop())
}

func asIamhero(uri string) string {
	return strings.Replace(uri, "redis://", "redis://iamhero:0123@", 1)
}

// The server of the address has ended, and another Redis got its port. Its data stays. One
// without a password takes any password for the user "default".
func TestPool_AnotherRedisOnThePort(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	t.Setenv(dockertool.PoolEnv, "")
	other, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, other.Stop()) })
	set := func(ctx context.Context, c *redis.Client) error { return c.Set(ctx, "key", "theirs", 0).Err() }
	require.NoError(t, ask(other.URI+"/1", set))
	for _, uri := range []string{asIamhero(other.URI), other.URI, strings.Replace(other.URI, "redis://", "redis://:0123@", 1)} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "1.redis"), []byte(uri+"\n"), 0o600))
		t.Setenv(dockertool.PoolEnv, dir)
		require.Nil(t, askPool(), uri)
		require.Error(t, ask(asIamhero(other.URI)+"/1", flush), "each connection is refused")
		require.NoError(t, ask(other.URI+"/1", func(ctx context.Context, c *redis.Client) error {
			got, err := c.Get(ctx, "key").Result()
			require.Equal(t, "theirs", got)
			return err
		}))
	}
}

// askPool is fromPool with its wait in the count, as in Start.
func askPool() *Container {
	defer dockertool.Waited("redis", utc.Now())
	c, _ := fromPool()
	return c
}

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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.redis"), []byte("redis://iamhero:0123@"+silent(t)+"\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)
	var took time.Duration
	counted := dockertool.Counted(t, "redis", func() {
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.redis"), []byte("redis://iamhero:0123@"+silent(t)+"\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)
	t.Setenv("DOCKER_HOST", "no such address://")
	t.Setenv("DOCKER_URL", "no such address://")
	var took time.Duration
	counted := dockertool.Counted(t, "redis", func() {
		begin := utc.Now()
		_, err := Start()
		took = utc.Now().Sub(begin)
		require.ErrorContains(t, err, "new pool")
	})
	require.Greater(t, took, 2*time.Second, "the dead one was asked")
	require.InDelta(t, took.Milliseconds(), counted, 300)
}
