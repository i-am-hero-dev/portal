//go:build night

package dockermongo

import (
	"context"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// The server was good when it was checked, and right after that another MongoDB has its
// port. It has a database of the same name with the same index: it keeps all of it.
func TestOnServer_AnotherServerAfterTheCheck(t *testing.T) {
	old := prefixAt(2*leftAfter) + "things"
	for name, tc := range map[string]struct {
		database string // "" is that of the session
		do       func(t testing.TB, c *Container, s *mg.Session)
	}{
		"end of a test": {do: func(t testing.TB, c *Container, s *mg.Session) {
			dropAndDisconnect(t, c, s, s.Collection("things").Database())
		}},
		"a kept database is given back": {do: func(t testing.TB, c *Container, s *mg.Session) {
			db := s.Collection("things").Database()
			schema, err := schemaOf(t.Context(), db)
			require.NoError(t, err)
			giveKept(t, "key", &kept{name: "test", schema: schema}, c, s, db)
		}},
		"a kept database is taken": {do: func(t testing.TB, c *Container, s *mg.Session) {
			db := s.Collection("things").Database()
			schema, err := schemaOf(t.Context(), db)
			require.NoError(t, err)
			key := runtime.FuncForPC(reflect.ValueOf(things).Pointer()).Name()
			shared.mu.Lock()
			shared.free = map[string][]*kept{key: {{name: "test_tasks", schema: schema}}}
			shared.mu.Unlock()
			databaseWith(t, c, things)
		}},
		"Stop": {do: func(t testing.TB, c *Container, _ *mg.Session) { require.Error(t, c.Stop()) }},
		"old databases": {database: old, do: func(t testing.TB, _ *Container, _ *mg.Session) {
			swept.Clear()
			if c := fromPool(); c != nil {
				if err := c.Stop(); err != nil {
					t.Logf("expected: %v", err)
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			swap, other := Replaceable(t)
			c := sharedContainer(t)
			ses := c.Session("test_tasks")
			connect(t, ses)
			require.NoError(t, things(ses))
			database := tc.database
			if database == "" {
				database = c.Name("test_tasks")
			} else {
				_, err := ses.Client().Database(database).Collection("things").InsertOne(t.Context(), bson.M{"key": 1})
				require.NoError(t, err)
			}
			theirs := mg.NewSessionBuilder(other.URI, database)
			connect(t, theirs)
			require.NoError(t, things(theirs))
			for _, collection := range []string{"things", "more"} {
				_, err := theirs.Collection(collection).InsertOne(t.Context(), bson.M{"key": 1})
				require.NoError(t, err)
			}

			swapped := false
			afterCheck = func(client *mongo.Client) {
				if !swapped {
					swapped = true
					swap()
					findDead(t, client)
				}
			}
			t.Cleanup(func() { afterCheck = func(*mongo.Client) {} })
			failureOf(t, func(t testing.TB) { tc.do(t, c, ses) })
			require.True(t, swapped)
			for _, collection := range []string{"things", "more"} {
				n, err := theirs.Collection(collection).CountDocuments(t.Context(), bson.M{})
				require.NoError(t, err)
				require.EqualValues(t, 1, n, collection)
			}
			if name == "Stop" {
				_, used := held.Load(c.prefix)
				require.False(t, used, "the prefix is given up all the same")
			}
		})
	}
}

// The port changes hands after the first write: the next one fails, and nothing reaches the
// other server.
func TestOnServer_AnotherServerInTheMiddleOfTheWork(t *testing.T) {
	swap, other := Replaceable(t)
	c := sharedContainer(t)
	theirs := mg.NewSessionBuilder(other.URI, "test_tasks")
	connect(t, theirs)
	_, err := theirs.Collection("things").InsertOne(t.Context(), bson.M{"key": 1})
	require.NoError(t, err)

	err = onServer(c.URI, c.host, time.Minute, func(ctx context.Context, client *mongo.Client) error {
		db := client.Database("test_tasks")
		_, err := db.Collection("things").DeleteMany(ctx, bson.M{})
		require.NoError(t, err, "the first write is on the server of the test")
		swap()
		findDead(t, client)
		return db.Drop(ctx)
	})
	require.Error(t, err)
	require.NotErrorIs(t, err, errOther, "the work had begun")
	n, err := theirs.Collection("things").CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

// The first connection at the end of a test is lost, as on a machine that is too busy.
func TestDropAndDisconnect_ASlowAnswerIsAskedAgain(t *testing.T) {
	c := sharedContainer(t)
	var asked atomic.Int32
	address, cut := forward(t, func() string {
		if asked.Load() == 1 {
			return "" // nobody
		}
		return hostPort(c)
	})
	slow := &Container{URI: "mongodb://" + address + "/?timeoutMS=15000", host: c.host, prefix: c.prefix}
	s, db := openDatabase(t, slow, newName())
	_, err := db.Collection("things").InsertOne(t.Context(), bson.M{"key": 1})
	require.NoError(t, err)
	asked.Store(1)
	cut()
	go func() {
		time.Sleep(4 * time.Second) // the first question gives up after 3
		asked.Store(2)
	}()
	dropAndDisconnect(t, slow, s, db)

	client := c.Session("test_look")
	connect(t, client)
	require.NotContains(t, names(t, client.Client()), db.Name())
}
