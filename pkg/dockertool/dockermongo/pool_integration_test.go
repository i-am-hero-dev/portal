//go:build night

package dockermongo

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// names lists the databases of the server without its own.
func names(t *testing.T, client *mongo.Client) []string {
	t.Helper()
	got, err := client.ListDatabaseNames(context.Background(), bson.M{"name": bson.M{"$nin": bson.A{"admin", "config", "local"}}})
	require.NoError(t, err)
	return got
}

// Two users of the shared server at once, as two test binaries of one package are: each
// has its own database under the same name, and the end of one leaves the other's. A
// server that does not answer is passed over, what a killed test left goes.
func TestPool_TwoUsersOfOneServer(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ctx := context.Background()
	server, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { giveBackEmpty(t, server) }) // it gets databases that are not ours
	client, err := mongo.Connect(options.Client().ApplyURI(server.URI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	young := prefixAt(leftAfter-time.Minute) + "test_tasks"
	for _, name := range []string{prefixAt(leftAfter+time.Minute) + "test_tasks", young, "somebodys"} {
		_, err = client.Database(name).Collection("things").InsertOne(ctx, bson.M{"n": 1})
		require.NoError(t, err)
	}

	swept.Clear() // an earlier test may have had the same container
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://127.0.0.1:1/\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "2.mongo"), []byte(address(server)), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)

	use := func() *Container {
		c := askPool()
		require.NotNil(t, c)
		require.Equal(t, server.URI, c.URI)
		require.Nil(t, c.Resource, "no container was started")
		ses := c.Session("test_tasks")
		require.NoError(t, ses.Connect(ctx))
		t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
		n, err := ses.Collection("things").CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
		_, err = ses.Collection("things").InsertOne(ctx, bson.M{"n": 1})
		require.NoError(t, err)
		return c
	}
	start := utc.Now()
	first, second := use(), use()
	require.Less(t, time.Since(start), 10*time.Second, "the dead one is asked once")
	mine, others := first.Name("test_tasks"), second.Name("test_tasks")
	require.ElementsMatch(t, []string{young, "somebodys", mine, others}, names(t, client))
	require.NoError(t, first.Stop())
	require.NoError(t, first.Stop())
	require.ElementsMatch(t, []string{young, "somebodys", others}, names(t, client))
	require.NoError(t, second.Stop())
	require.ElementsMatch(t, []string{young, "somebodys"}, names(t, client))
	locks, err := filepath.Glob(filepath.Join(dir, "*.used"))
	require.NoError(t, err)
	require.Empty(t, locks)
}

// askPool is fromPool with its wait in the count, as in Start.
func askPool() *Container {
	defer dockertool.Waited("mongo", utc.Now())
	return fromPool()
}

// address is what the script writes for the server.
func address(c *Container) string { return c.URI + " " + c.Resource.Container.Config.Hostname + "\n" }

// prefixAt is a prefix that was made so long ago.
func prefixAt(ago time.Duration) string {
	return "t" + strconv.FormatInt(utc.Now().Add(-ago).Unix(), 10) + "_0a1b2c3d_"
}

// The server of the address has ended, and another MongoDB got its port. It has a database
// with a name like that of a test.
func TestPool_AnotherMongoOnThePort(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	other, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { giveBackEmpty(t, other) }) // it gets databases that are not ours
	client, err := mongo.Connect(options.Client().ApplyURI(other.URI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(context.Background()) })
	theirs := prefixAt(2*leftAfter) + "things"
	_, err = client.Database(theirs).Collection("things").InsertOne(context.Background(), bson.M{"n": 1})
	require.NoError(t, err)
	for _, host := range []string{" iamhero-0123", ""} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte(other.URI+host+"\n"), 0o600))
		t.Setenv(dockertool.PoolEnv, dir)
		require.Nil(t, askPool(), host)
		require.Equal(t, []string{theirs}, names(t, client), host)
	}
}

// A test binary may be suspended, or run for long: age alone does not make its databases
// left behind. A killed one gives the lock back.
func TestPool_OldDatabases(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ctx := context.Background()
	server, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { giveBackEmpty(t, server) }) // it gets databases that are not ours
	client, err := mongo.Connect(options.Client().ApplyURI(server.URI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	t.Setenv(dockertool.PoolEnv, t.TempDir())
	prefix := prefixAt(2 * leftAfter)
	both := []string{prefix + "a", prefix + "b"}
	for _, name := range both {
		_, err = client.Database(name).Collection("things").InsertOne(ctx, bson.M{"n": 1})
		require.NoError(t, err)
	}
	lock, err := dockertool.Lock(lockName(prefix))
	require.NoError(t, err)
	require.NotNil(t, lock)
	require.NoError(t, dropLeft(ctx, client, utc.Now().Add(-leftAfter)))
	require.ElementsMatch(t, both, names(t, client), "its binary still runs")
	require.NoError(t, lock.Close())
	require.NoError(t, dropLeft(ctx, client, utc.Now().Add(-leftAfter)))
	require.Empty(t, names(t, client))
	require.NoFileExists(t, lock.Name())
}

// Without a lock another binary would drop our databases one day.
func TestPool_NoLock(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	server, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, server.Stop()) })
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte(address(server)), 0o600))
	require.NoError(t, os.Chmod(dir, 0o500))       //nolint:gosec // a folder
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // as above
	t.Setenv(dockertool.PoolEnv, dir)
	require.Nil(t, askPool())
}

// With no shared server that answers a test starts its own.
func TestPool_NoServerAnswers(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://127.0.0.1:1/\n"), 0o600))
	t.Setenv(dockertool.PoolEnv, dir)
	for c := takeIdle(); c != nil; c = takeIdle() { // of the tests before, it would be taken first
		require.NoError(t, c.remove())
	}
	c, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Stop()) })
	require.NotNil(t, c.Resource, "a container of its own")
	require.NotContains(t, c.URI, "127.0.0.1:1/")
}
