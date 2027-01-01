package dockermongo

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ory/dockertest/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// leftAfter is when the databases of a test binary that has ended count as left behind: a
// killed one cannot drop its databases.
const leftAfter = time.Hour

// ours matches the names that newPrefix begins, with the time in seconds.
var ours = regexp.MustCompile(`^t([0-9]{10})_[0-9a-f]{8}_`)

// newPrefix begins the names of the databases of one Container: other test binaries,
// also of other checkouts, use the same server and the same names after it. MongoDB
// allows 63 characters for all of it.
func newPrefix() string {
	random := make([]byte, 4)
	_, _ = rand.Read(random) // it never fails
	return "t" + strconv.FormatInt(utc.Now().Unix(), 10) + "_" + hex.EncodeToString(random) + "_"
}

// Name is the name on the server of the test's database db.
func (c *Container) Name(db string) string { return c.prefix + db }

// Session is a session, not connected yet, on the test's database db.
func (c *Container) Session(db string) *mg.Session {
	dockertool.UsesDatabase(c.Name(db))
	return mg.NewSessionBuilder(c.URI, c.Name(db))
}

// held are the locks of the prefixes that this process uses on a shared server. While a
// lock is held nobody takes the databases for left behind, however old they are.
var held sync.Map // prefix -> *os.File

func lockName(prefix string) string { return "mongo-" + prefix + ".used" }

// release gives the prefix up once its databases are gone.
func release(prefix string, lock *os.File) {
	held.Delete(prefix)
	_ = os.Remove(lock.Name())
	_ = lock.Close()
}

// swept are the servers whose old databases this process has dropped: once is enough.
var swept sync.Map

// fromPool returns a part of the server that is there for all tests, or nil.
func fromPool() *Container {
	var at string
	uri := dockertool.FromPool("mongo", func(uri, host string) error {
		at = host
		return onServer(uri, host, 20*time.Second, func(ctx context.Context, client *mongo.Client) error {
			if _, done := swept.LoadOrStore(uri+" "+host, true); done {
				return nil
			}
			// The server is good without it, and the next test binary tries again.
			if err := dropLeft(ctx, client, utc.Now().Add(-leftAfter)); err != nil {
				fmt.Fprintf(os.Stderr, "dockermongo: old databases stay on the shared server: %v\n", err)
			}
			return nil
		})
	})
	if uri == "" {
		return nil
	}
	pool, err := dockertest.NewPool("") // for the messages about a dead Docker
	if err != nil {
		return nil
	}
	prefix := newPrefix()
	lock, err := dockertool.Lock(lockName(prefix))
	if err != nil || lock == nil {
		fmt.Fprintf(os.Stderr, "dockermongo: the shared server is not used, its databases cannot be marked as ours: %v\n", err)
		return nil
	}
	held.Store(prefix, lock)
	return &Container{URI: uri, Pool: pool, prefix: prefix, shared: true, host: at}
}

// ready says whether the server of the container answers at its address, and no other one.
func (c *Container) ready(limit time.Duration) error {
	return onServer(c.URI, c.host, limit, func(context.Context, *mongo.Client) error { return nil })
}

// still is ready for a server that was ready before. One slow answer on a busy machine is
// not the end of it.
func (c *Container) still() (err error) {
	for range 2 {
		if err = c.ready(20 * time.Second); err == nil {
			return nil
		}
	}
	return err
}

// dropLeft drops the databases that tests made before the time, unless the process that
// made them still runs.
func dropLeft(ctx context.Context, client *mongo.Client, before time.Time) error {
	locks := map[string]*os.File{} // nil: in use
	var failed error
	err := dropWhere(ctx, client, func(name string) bool {
		m := ours.FindStringSubmatch(name)
		if m == nil {
			return false
		}
		if made, err := strconv.ParseInt(m[1], 10, 64); err != nil || !time.Unix(made, 0).Before(before) {
			return false
		}
		prefix := m[0]
		if _, known := locks[prefix]; !known {
			lock, err := dockertool.Lock(lockName(prefix))
			failed = errors.Join(failed, err)
			locks[prefix] = lock
		}
		return locks[prefix] != nil
	})
	for prefix, lock := range locks {
		if lock != nil {
			release(prefix, lock)
		}
	}
	return errors.Join(failed, err)
}

func dropWhere(ctx context.Context, client *mongo.Client, drop func(name string) bool) error {
	names, err := client.ListDatabaseNames(ctx, bson.M{"name": bson.M{"$nin": bson.A{"admin", "config", "local"}}})
	if err != nil {
		return err
	}
	for _, name := range names {
		if !drop(name) {
			continue
		}
		if err := client.Database(name).Drop(ctx); err != nil {
			return err
		}
	}
	return nil
}

// dropOurs drops the databases of the container and gives their prefix up. When that fails
// on a shared server they count as left behind later. Another server that got the port since
// is left alone.
func (c *Container) dropOurs() error {
	err := onServer(c.URI, c.host, 20*time.Second, func(ctx context.Context, client *mongo.Client) error {
		return dropWhere(ctx, client, func(name string) bool { return strings.HasPrefix(name, c.prefix) })
	})
	if lock, ok := held.Load(c.prefix); ok {
		release(c.prefix, lock.(*os.File)) //nolint:forcetypeassert // nothing else is stored
	}
	return err
}
