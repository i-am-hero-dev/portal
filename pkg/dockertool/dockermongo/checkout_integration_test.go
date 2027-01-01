//go:build night

package dockermongo

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// failing is a test that may fail: it keeps the reason.
type failing struct {
	testing.TB
	reason string
}

func (f *failing) Fatalf(format string, args ...any) {
	f.reason = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// Errorf is expected where the server goes away in the middle of the work.
func (f *failing) Errorf(format string, args ...any) { f.Logf("expected: "+format, args...) }

// failureOf runs do as a test of its own and returns why it failed.
func failureOf(t *testing.T, do func(t testing.TB)) string {
	t.Helper()
	f, done := &failing{TB: t}, make(chan struct{})
	go func() {
		defer close(done)
		do(f)
	}()
	<-done
	return f.reason
}

// connect opens the session until the end of the test, or until the test closes it itself.
func connect(t *testing.T, s *mg.Session) {
	t.Helper()
	require.NoError(t, s.Connect(t.Context()))
	t.Cleanup(func() {
		if err := s.Client().Disconnect(context.Background()); !errors.Is(err, mongo.ErrClientDisconnected) {
			require.NoError(t, err)
		}
	})
}

// findDead lets the driver find its connection dead, and connect again if it can.
func findDead(t *testing.T, client *mongo.Client) {
	t.Helper()
	for range 2 {
		t.Logf("after the port changed hands: %v", client.Ping(context.Background(), nil))
	}
}

// The server of the package answered, and before the session of the test opens another
// MongoDB gets the port. That one has a database that looks like the one kept for the test.
func TestDatabaseWith_AnotherServerBetweenTheQuestionAndTheSession(t *testing.T) {
	for name, kept := range map[string]bool{"a kept database": true, "a new database": false} {
		t.Run(name, func(t *testing.T) {
			swap, other := Replaceable(t)
			database := "theirs"
			if kept {
				t.Run("before", func(t *testing.T) { database = DatabaseWith(t, things).Collection("things").Database().Name() })
			}
			theirs := mg.NewSessionBuilder(other.URI, database)
			connect(t, theirs)
			require.NoError(t, things(theirs))
			for _, collection := range []string{"things", "more"} {
				_, err := theirs.Collection(collection).InsertOne(t.Context(), bson.M{"key": 1})
				require.NoError(t, err)
			}

			asked := sharedContainer(t)
			swap()
			reason := failureOf(t, func(t testing.TB) { databaseWith(t, asked, things) })
			require.Contains(t, reason, "another server is there")
			require.Equal(t, []string{database}, names(t, theirs.Client()))
			for _, collection := range []string{"things", "more"} {
				n, err := theirs.Collection(collection).CountDocuments(t.Context(), bson.M{})
				require.NoError(t, err)
				require.EqualValues(t, 1, n, collection)
			}
		})
	}
}
