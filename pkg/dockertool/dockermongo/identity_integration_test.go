//go:build night

package dockermongo

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
)

// stranger is a MongoDB with a database of somebody else. untouched fails the test when it
// has not that one, or more.
func stranger(t *testing.T, database string) (other *Container, untouched func()) {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	t.Setenv(dockertool.PoolEnv, "")
	other, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { giveBackEmpty(t, other) })
	theirs := mg.NewSessionBuilder(other.URI, database)
	require.NoError(t, theirs.Connect(t.Context()))
	t.Cleanup(func() { _ = theirs.Client().Disconnect(context.Background()) })
	_, err = theirs.Collection("things").InsertOne(t.Context(), bson.M{"n": 1})
	require.NoError(t, err)
	return other, func() {
		t.Helper()
		require.Equal(t, []string{database}, names(t, theirs.Client()))
		n, err := theirs.Collection("things").CountDocuments(t.Context(), bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	}
}

func requireGone(t *testing.T, c *Container) {
	t.Helper()
	_, err := c.Pool.Client.InspectContainer(c.Resource.Container.ID)
	require.Error(t, err, "it is not kept for another test")
}

// A container of our own ended while a test had it, and another MongoDB has the port.
func TestStop_LeavesAnotherServerOnTheOwnPortAlone(t *testing.T) {
	other, untouched := stranger(t, "theirs")
	ours, err := Start()
	require.NoError(t, err)
	ours.URI = other.URI
	require.NoError(t, ours.Stop())
	untouched()
	requireGone(t, ours)
}

// It ended while it waited for the next test.
func TestStart_AnotherServerGotThePortOfAKeptOne(t *testing.T) {
	other, untouched := stranger(t, "theirs")
	for c := takeIdle(); c != nil; c = takeIdle() {
		require.NoError(t, c.remove())
	}
	ours, err := Start()
	require.NoError(t, err)
	require.NoError(t, ours.Stop())
	require.Len(t, idle.free, 1)
	idle.free[0].URI = other.URI

	next, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, next.Stop()) })
	require.NotEqual(t, other.URI, next.URI)
	requireGone(t, ours)
	require.NoError(t, next.Stop())
	untouched()
}

// Docker may lead the port of a new container to another one.
func TestAwait_AnotherServerOnThePort(t *testing.T) {
	other, untouched := stranger(t, "theirs")
	ours, err := Start()
	require.NoError(t, err)
	pool := *ours.Pool
	pool.MaxWait = time.Second
	_, err = await(&pool, ours.Resource, other.URI)
	require.ErrorContains(t, err, "dockermongo: connect")
	requireGone(t, ours)
	untouched()
}

// The tests of a package share a container of their own.
func TestShared_AnotherServerGotThePortOfOurOwn(t *testing.T) {
	other, untouched := stranger(t, "theirs")
	StopShared()
	t.Cleanup(StopShared)
	ours := sharedContainer(t)
	require.False(t, ours.shared)
	ours.URI = other.URI
	_, err := OwnDatabase(t).Collection("things").InsertOne(t.Context(), bson.M{"n": 1})
	require.NoError(t, err)
	require.NotSame(t, ours, shared.c)
	untouched()
}

// The shared server of the machine has ended since the test took a part of it. A database
// of the other server has the name that the test gave its own.
func TestStop_LeavesAnotherServerOnThePortAlone(t *testing.T) {
	swap, other := Replaceable(t)
	c := fromPool()
	require.NotNil(t, c)
	swap()
	theirs := mg.NewSessionBuilder(other.URI, c.Name("things"))
	require.NoError(t, theirs.Connect(t.Context()))
	t.Cleanup(func() { // the next test may get this server
		require.NoError(t, theirs.Collection("things").Database().Drop(context.Background()))
		_ = theirs.Client().Disconnect(context.Background())
	})
	_, err := theirs.Collection("things").InsertOne(t.Context(), bson.M{"n": 1})
	require.NoError(t, err)

	lock, held := held.Load(c.prefix)
	require.True(t, held)
	require.ErrorContains(t, c.Stop(), "another server is there")
	require.Equal(t, []string{c.Name("things")}, names(t, theirs.Client()))
	require.NoFileExists(t, lock.(*os.File).Name(), "the prefix is given up all the same") //nolint:forcetypeassert // nothing else is stored
}

// The server ends while a test runs, and another MongoDB on its port has a database of the
// same name. The end of the test leaves it there, whichever way the test got its own.
func TestDatabases_AnotherServerGetsThePortDuringATest(t *testing.T) {
	for name, ask := range map[string]func(t *testing.T) *mg.Session{
		"OwnDatabase":   func(t *testing.T) *mg.Session { return OwnDatabase(t) },
		"DatabaseWith":  func(t *testing.T) *mg.Session { return DatabaseWith(t, things) },
		"SharedSession": func(t *testing.T) *mg.Session { return SharedSession(t, "test_tasks") },
	} {
		t.Run(name, func(t *testing.T) {
			swap, other := Replaceable(t)
			var theirs *mg.Session
			t.Run("test", func(t *testing.T) {
				ses := ask(t)
				theirs = mg.NewSessionBuilder(other.URI, ses.Collection("things").Database().Name())
				require.NoError(t, theirs.Connect(t.Context()))
				_, err := theirs.Collection("things").InsertOne(t.Context(), bson.M{"n": 1})
				require.NoError(t, err)
				swap()
				require.Eventually(t, func() bool { return ses.Client().Ping(t.Context(), nil) == nil }, 10*time.Second, 50*time.Millisecond, "its client is on the other server now")
			})
			t.Cleanup(func() { _ = theirs.Client().Disconnect(context.Background()) })
			n, err := theirs.Collection("things").CountDocuments(t.Context(), bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		})
	}
}

// Two tests ask for one name: the second finds nothing of the first, no index either, and
// the database of the first is gone. A test that asks again gets the session it has.
func TestSharedSession_EachTestHasItsOwn(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	var databases []string
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			ses := SharedSession(t, "test_tasks")
			require.Same(t, ses, SharedSession(t, "test_tasks"))
			require.NotSame(t, ses, SharedSession(t, "test_others"))
			things := ses.Collection("things")
			require.NotContains(t, databases, things.Database().Name())
			databases = append(databases, things.Database().Name())
			for range 2 {
				_, err := things.InsertOne(t.Context(), bson.M{"n": 1})
				require.NoError(t, err)
			}
			n, err := things.CountDocuments(t.Context(), bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 2, n)
			require.NoError(t, things.Drop(t.Context()))
			_, err = things.Indexes().CreateOne(t.Context(), mongo.IndexModel{Keys: bson.D{{Key: "n", Value: 1}}, Options: options.Index().SetUnique(true)})
			require.NoError(t, err)
			_, err = things.InsertOne(t.Context(), bson.M{"n": 1})
			require.NoError(t, err)
		})
	}
	have := names(t, OwnDatabase(t).Client())
	for _, name := range databases {
		require.NotContains(t, have, name)
	}
}
