package dockermongo

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// ReplicaSet returns a session on a MongoDB of the test's own that is a replica set of one
// member, for a test that needs a transaction: the shared server is a standalone one and
// has none. It costs a container for each call, so all else takes OwnDatabase. The server
// is removed when the test ends.
func ReplicaSet(t testing.TB) *mg.Session {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	defer dockertool.Waited("mongo", utc.Now())
	pool, err := dockertest.NewPool("")
	if err != nil {
		t.Fatalf("dockermongo: new pool: %v", err)
	}
	pool.MaxWait = startWait / startTries
	c, err := tries(pool, startMember)
	if err != nil {
		t.Fatalf("start a replica set: %v", err)
	}
	t.Cleanup(func() {
		if err := c.remove(); err != nil {
			t.Errorf("remove the replica set: %v", err)
		}
	})
	if err = c.initiate(); err != nil {
		t.Fatalf("dockermongo: make the replica set: %v", err)
	}
	s, _ := openDatabase(t, c, "replica")
	t.Cleanup(func() { disconnect(t, s) })
	return s
}

// startMember runs the container of the only member, not in a set yet.
func startMember(pool *dockertest.Pool) (*Container, error) {
	resource, err := dockertool.RunWith(pool, "mongo", "7", []string{"--replSet", "rs0"}, "/data/db")
	if err != nil {
		return nil, fmt.Errorf("dockermongo: run: %w", err)
	}
	// directConnection: the member calls itself by its address inside the container.
	uri := fmt.Sprintf("mongodb://127.0.0.1:%s/?directConnection=true&timeoutMS=%d", resource.GetPort("27017/tcp"), opTimeout.Milliseconds())
	return await(pool, resource, uri)
}

// initiate makes the server the primary of a set of one and waits until it takes writes.
func (c *Container) initiate() error {
	return onServer(c.URI, c.host, time.Minute, func(ctx context.Context, client *mongo.Client) error {
		admin := client.Database("admin")
		if err := admin.RunCommand(ctx, bson.D{{Key: "replSetInitiate", Value: bson.D{
			{Key: "_id", Value: "rs0"},
			{Key: "members", Value: bson.A{bson.D{{Key: "_id", Value: 0}, {Key: "host", Value: "127.0.0.1:27017"}}}},
		}}}).Err(); err != nil {
			return err
		}
		for {
			var hello struct {
				Primary bool `bson:"isWritablePrimary"`
			}
			if err := admin.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
				return err
			}
			if hello.Primary {
				return nil
			}
			select {
			case <-ctx.Done():
				return errors.Join(errors.New("the member did not become the primary"), ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
}
