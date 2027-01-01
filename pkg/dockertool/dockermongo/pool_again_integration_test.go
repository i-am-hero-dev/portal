//go:build night

package dockermongo

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
)

// A test used the shared server and gave it back. Then the server ended, and maybe another
// MongoDB got its port. The next test of the same binary starts its own and leaves the other alone.
func TestPool_TheServerEndsBetweenTwoStarts(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ctx := context.Background()
	servers := make([]*Container, 2)
	t.Setenv(dockertool.PoolEnv, "")
	for i := range servers {
		c, err := Start()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, c.Stop()) })
		servers[i] = c
	}
	for name, next := range map[string]string{"nobody": "", "another MongoDB": hostPort(servers[1])} {
		t.Run(name+" has the port", func(t *testing.T) {
			var to atomic.Value
			to.Store(hostPort(servers[0]))
			address, cut := forward(t, func() string { return to.Load().(string) }) //nolint:forcetypeassert // always a string
			usePool(t, address, servers[0])
			for c := takeIdle(); c != nil; c = takeIdle() { // of the test before, it would be taken first
				require.NoError(t, c.remove())
			}
			for range 2 {
				c, err := Start()
				require.NoError(t, err)
				require.True(t, c.shared)
				require.NoError(t, c.Stop())
			}

			to.Store(next)
			cut()
			c, err := Start()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, c.Stop()) })
			require.False(t, c.shared)
			require.NotContains(t, c.URI, address)
			ses := c.Session("test_tasks")
			require.NoError(t, ses.Connect(ctx))
			t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
			_, err = ses.Collection("things").InsertOne(ctx, bson.M{"n": 1})
			require.NoError(t, err)
			other := servers[1].Session("test_tasks")
			require.NoError(t, other.Connect(ctx))
			t.Cleanup(func() { _ = other.Client().Disconnect(ctx) })
			require.Empty(t, names(t, other.Client()))
		})
	}
}

// The same for a package whose tests share one handle, whichever way they ask for it.
func TestShared_TheServerEndsBetweenTwoTests(t *testing.T) {
	ctx := context.Background()
	for name, ask := range map[string]func(t *testing.T) *mg.Session{
		"OwnDatabase":     func(t *testing.T) *mg.Session { return OwnDatabase(t) },
		"DatabaseWith":    func(t *testing.T) *mg.Session { return DatabaseWith(t, things) },
		"SharedSession":   func(t *testing.T) *mg.Session { return SharedSession(t, "test_tasks") },
		"PackageDatabase": func(t *testing.T) *mg.Session { return PackageDatabase(t) },
	} {
		t.Run(name, func(t *testing.T) {
			swap, other := Replaceable(t)
			t.Run("before", func(t *testing.T) {
				_, err := ask(t).Collection("things").InsertOne(ctx, bson.M{"key": 1})
				require.NoError(t, err)
				require.True(t, shared.c.shared)
			})

			swap()
			_, err := ask(t).Collection("things").InsertOne(ctx, bson.M{"key": 1})
			require.NoError(t, err)
			require.False(t, shared.c.shared)
			ses := other.Session("test_tasks")
			require.NoError(t, ses.Connect(ctx))
			t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })
			require.Empty(t, names(t, ses.Client()), "nothing is written to the other server")
		})
	}
}
