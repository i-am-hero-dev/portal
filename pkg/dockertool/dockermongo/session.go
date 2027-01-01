package dockermongo

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
)

// openDatabase asks once more, on the client that the test gets, whose server it is: the
// port may have changed hands since the container was asked.
func openDatabase(t testing.TB, c *Container, name string) (*mg.Session, *mongo.Database) {
	t.Helper()
	s := c.Session(name)
	if err := s.Connect(context.Background()); err != nil {
		t.Fatalf("connect mongo: %v", dockertool.Explain(c.Pool, err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := isServer(ctx, s.Client(), c.host); err != nil {
		disconnect(t, s)
		t.Fatalf("the server of the package could not be confirmed on the session of the test: %v", err)
	}
	return s, s.Client().Database(c.Name(name))
}

func disconnect(t testing.TB, s *mg.Session) {
	t.Helper()
	if err := s.Client().Disconnect(context.Background()); err != nil {
		t.Errorf("disconnect mongo: %v", err)
	}
}

// change works on the database of a test through onServer, not through the session of the
// test. done is false when it could not: with an error when it began.
func change(t testing.TB, c *Container, db *mongo.Database, do func(context.Context, *mongo.Database) error) (done bool, err error) {
	t.Helper()
	// One slow answer on a busy machine is no reason to leave the database there: asked again,
	// as long as nothing was done.
	for range 2 {
		err = onServer(c.URI, c.host, time.Minute, func(ctx context.Context, client *mongo.Client) error {
			return do(ctx, client.Database(db.Name()))
		})
		if !errors.Is(err, errOther) {
			break
		}
	}
	if errors.Is(err, errOther) {
		t.Logf("the database of the test is left as it is: %v", err)
		return false, nil
	}
	return err == nil, err
}

func dropAndDisconnect(t testing.TB, c *Container, s *mg.Session, db *mongo.Database) {
	t.Helper()
	_, err := change(t, c, db, func(ctx context.Context, db *mongo.Database) error { return db.Drop(ctx) })
	if err != nil {
		t.Errorf("drop the database of the test: %v", err)
	}
	disconnect(t, s)
}
