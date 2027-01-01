package dockermongo

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// OwnDatabase returns a session on a new database of the shared container that no other
// test has, with the same start-on-first-use and skip rules as SharedSession. It is dropped
// when the test ends. Tests that use it can run in parallel (t.Parallel) on one MongoDB,
// where Start would give each its own.
func OwnDatabase(t testing.TB) *mg.Session {
	t.Helper()
	c := sharedContainer(t)
	s, db := openDatabase(t, c, newName())
	t.Cleanup(func() { dropAndDisconnect(t, c, s, db) })
	return s
}

// kept is an emptied database that has the schema and nothing else.
type kept struct {
	name   string
	schema map[string]string
}

// DatabaseWith is OwnDatabase for a package with a hundred tests or more that all begin
// with the same collections and indexes. schema makes them in a new database, and no
// documents. A database whose test left them as they were is emptied and goes to the next
// test with the same schema; one that a test changed is dropped. Schemas are told apart by
// the name of the function, so it is a function of the package, not a literal or a method.
//
// MongoDB makes the indexes of new databases one after another, so hundreds of new ones at
// once are slow.
func DatabaseWith(t testing.TB, schema func(*mg.Session) error) *mg.Session {
	t.Helper()
	return databaseWith(t, sharedContainer(t), schema)
}

func databaseWith(t testing.TB, c *Container, schema func(*mg.Session) error) *mg.Session {
	t.Helper()
	key := runtime.FuncForPC(reflect.ValueOf(schema).Pointer()).Name()
	for {
		k := takeKept(key)
		if k == nil {
			break
		}
		s, db := openDatabase(t, c, k.name)
		// What the earlier test left running may have written after its end.
		same := false
		_, err := change(t, c, db, func(ctx context.Context, db *mongo.Database) (err error) {
			same, err = reset(ctx, db, k.schema)
			return err
		})
		if err == nil && same {
			t.Cleanup(func() { giveKept(t, key, k, c, s, db) })
			return s
		}
		if err != nil {
			t.Logf("the database of an earlier test is dropped: %v", err)
		}
		dropAndDisconnect(t, c, s, db)
	}
	k := &kept{name: newName()}
	s, db := openDatabase(t, c, k.name)
	err := schema(s)
	if err == nil {
		k.schema, err = schemaOf(context.Background(), db)
	}
	if err != nil {
		dropAndDisconnect(t, c, s, db)
		t.Fatalf("make the schema of the test database: %v", err)
	}
	t.Cleanup(func() { giveKept(t, key, k, c, s, db) })
	return s
}

func newName() string { return "test_" + bson.NewObjectID().Hex() }

func takeKept(key string) *kept {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	free := shared.free[key]
	if len(free) == 0 {
		return nil
	}
	shared.free[key] = free[:len(free)-1]
	return free[len(free)-1]
}

// giveKept empties the database of a finished test for the next one with this schema.
func giveKept(t testing.TB, key string, k *kept, c *Container, s *mg.Session, db *mongo.Database) {
	t.Helper()
	same := false
	done, err := change(t, c, db, func(ctx context.Context, db *mongo.Database) (err error) {
		same, err = reset(ctx, db, k.schema)
		return err
	})
	if !done && err == nil {
		disconnect(t, s)
		return
	}
	if err != nil {
		t.Errorf("empty the database of the test: %v", err)
	}
	if err != nil || !same {
		dropAndDisconnect(t, c, s, db)
		return
	}
	disconnect(t, s)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if shared.free == nil {
		shared.free = map[string][]*kept{}
	}
	shared.free[key] = append(shared.free[key], k)
}

// profileLog is where MongoDB writes the queries that a test measured. It can
// only be dropped, and only with the profiler off.
const profileLog = "system.profile"

// special marks a view or a time series. A database with one is not used again: they have
// collections of the server behind them.
const special = "special"

// reset brings a database back to the schema: the documents go, and so does each collection
// beside the schema. same is false when one of the schema was changed, or one is special.
func reset(ctx context.Context, db *mongo.Database, schema map[string]string) (same bool, err error) {
	have, err := schemaOf(ctx, db)
	if err != nil {
		return false, err
	}
	for _, is := range have {
		if is == special {
			return false, nil
		}
	}
	for name, was := range schema {
		if have[name] != was {
			return false, nil
		}
	}
	if _, on := have[profileLog]; on {
		if err := db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err(); err != nil {
			return false, err
		}
	}
	for name := range have {
		if _, ours := schema[name]; ours {
			_, err = db.Collection(name).DeleteMany(ctx, bson.M{})
		} else {
			err = db.Collection(name).Drop(ctx)
		}
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
	}
	return true, nil
}

// schemaOf describes each collection: its kind, options and indexes.
func schemaOf(ctx context.Context, db *mongo.Database) (map[string]string, error) {
	cursor, err := db.ListCollections(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	var all []struct {
		Name    string   `bson:"name"`
		Type    string   `bson:"type"`
		Options bson.Raw `bson:"options"`
	}
	if err := cursor.All(ctx, &all); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for _, c := range all {
		if c.Name == profileLog {
			out[c.Name] = ""
			continue
		}
		if c.Type != "collection" {
			out[c.Name] = special
			continue
		}
		cursor, err := db.Collection(c.Name).Indexes().List(ctx)
		if err != nil {
			return nil, err
		}
		var raw []bson.Raw
		if err := cursor.All(ctx, &raw); err != nil {
			return nil, err
		}
		indexes := make([]string, 0, len(raw))
		for _, index := range raw {
			indexes = append(indexes, index.String())
		}
		slices.Sort(indexes)
		out[c.Name] = c.Options.String() + " " + strings.Join(indexes, " ")
	}
	return out, nil
}
