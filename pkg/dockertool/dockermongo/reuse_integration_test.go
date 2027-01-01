//go:build night

package dockermongo

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
)

// Without the servers of the test run: these tests look at the containers.
func TestMain(m *testing.M) {
	if err := os.Unsetenv(dockertool.PoolEnv); err != nil {
		panic(err)
	}
	os.Exit(Main(m))
}

func stopAtEnd(t *testing.T, c *Container) {
	t.Helper()
	t.Cleanup(func() { require.NoError(t, c.Stop()) })
}

// The next test gets the same server with nothing in it; two at once get
// two servers.
func TestStart_ReusesAnEmptiedContainer(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ctx := context.Background()
	first, err := Start()
	require.NoError(t, err)
	second, err := Start()
	require.NoError(t, err)
	stopAtEnd(t, second)
	require.NotEqual(t, first.URI, second.URI, "a container in use is not handed out")

	ses := first.Session("test_a")
	require.NoError(t, ses.Connect(ctx))
	client := ses.Client()
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	_, err = ses.Collection("things").InsertOne(ctx, bson.M{"n": 1})
	require.NoError(t, err)

	require.NoError(t, first.Stop())
	again, err := Start()
	require.NoError(t, err)
	stopAtEnd(t, again)
	require.Equal(t, first.URI, again.URI)
	names, err := client.ListDatabaseNames(ctx, bson.M{"name": bson.M{"$nin": bson.A{"admin", "config", "local"}}})
	require.NoError(t, err)
	require.Empty(t, names)
}

// A second Stop does nothing: not while the server is free, and not when the
// next test already has it.
func TestStop_TwiceGivesTheServerToOneTest(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	first, err := Start()
	require.NoError(t, err)
	require.NoError(t, first.Stop())
	require.NoError(t, first.Stop())
	second, err := Start()
	require.NoError(t, err)
	stopAtEnd(t, second)
	require.Equal(t, first.URI, second.URI)

	require.NoError(t, first.Stop(), "a late Stop of the test before")
	third, err := Start()
	require.NoError(t, err)
	stopAtEnd(t, third)
	require.NotEqual(t, second.URI, third.URI, "the second test still has its server")
}

// A package with Main may use the shared container too: the end of Main
// removes both kinds and does not wait for itself.
func TestFinish_RemovesTheSharedAndTheFreeContainers(t *testing.T) {
	common := sharedContainer(t)
	c, err := Start()
	require.NoError(t, err)
	require.NotEqual(t, common.URI, c.URI)
	require.NoError(t, c.Stop())

	done := make(chan struct{})
	go func() { finish(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("finish hangs")
	}
	t.Cleanup(reuse) // for the tests after this one
	for _, r := range []*Container{c, common} {
		_, err := r.Pool.Client.InspectContainer(r.Resource.Container.ID)
		require.Error(t, err, "the container is gone")
	}
}

// Both servers of Replaceable are good after its test, whatever name a database has there:
// the next test gets them, with nothing in them.
func TestReplaceable_ItsServersGoToTheNextTest(t *testing.T) {
	var had []string
	t.Run("before", func(t *testing.T) {
		swap, other := Replaceable(t)
		c := sharedContainer(t)
		for uri, name := range map[string]string{c.URI: "somebodys", other.URI: c.Name("things")} {
			s := mg.NewSessionBuilder(uri, name)
			connect(t, s)
			_, err := s.Collection("things").InsertOne(t.Context(), bson.M{"n": 1})
			require.NoError(t, err)
		}
		had = append(had, c.host, other.host)
		swap()
	})
	var got []string
	for range had {
		c, err := Start()
		require.NoError(t, err)
		stopAtEnd(t, c)
		got = append(got, c.host)
		s := c.Session("test_tasks")
		connect(t, s)
		require.Empty(t, names(t, s.Client()))
	}
	require.ElementsMatch(t, had, got)
}
