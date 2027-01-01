//go:build night

package dockermongo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

func unique(field string) mongo.IndexModel {
	return mongo.IndexModel{Keys: bson.D{{Key: field, Value: 1}}, Options: options.Index().SetUnique(true)}
}

// The documents, indexes and settings of a test end with it, while others go on. What it
// leaves in the database of the package is there for the next one.
func TestOwnDatabase_IsDroppedWithItsTest(t *testing.T) {
	ctx := context.Background()
	stays := OwnDatabase(t)
	_, err := stays.Collection("things").InsertOne(ctx, bson.M{"n": 1})
	require.NoError(t, err)
	var had, pack string
	t.Run("one test", func(t *testing.T) {
		shared := PackageDatabase(t).Collection("things")
		pack = shared.Database().Name()
		_, err := shared.InsertOne(ctx, bson.M{"tenantID": "one"})
		require.NoError(t, err)
		db := OwnDatabase(t).Collection("things").Database()
		had = db.Name()
		require.NotEqual(t, pack, had)
		require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err())
		n, err := db.Collection("things").CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
		_, err = db.Collection("things").InsertOne(ctx, bson.M{"n": 1})
		require.NoError(t, err)
		require.Contains(t, names(t, stays.Client()), had)
	})
	left := names(t, stays.Client())
	require.NotContains(t, left, had)
	require.Contains(t, left, stays.Collection("things").Database().Name())
	again := PackageDatabase(t).Collection("things")
	require.Equal(t, pack, again.Database().Name())
	n, err := again.CountDocuments(ctx, bson.M{"tenantID": "one"})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

func TestOwnDatabase_AnIndexStaysWithItsTest(t *testing.T) {
	ctx := context.Background()
	t.Run("makes a unique index", func(t *testing.T) {
		_, err := OwnDatabase(t).Collection("things").Indexes().CreateOne(ctx, unique("n"))
		require.NoError(t, err)
	})
	t.Run("has the same value twice", func(t *testing.T) {
		_, err := OwnDatabase(t).Collection("things").InsertMany(ctx, []bson.M{{"n": 1}, {"n": 1}})
		require.NoError(t, err)
	})
}

func things(s *mg.Session) error {
	_, err := s.Collection("things").Indexes().CreateOne(context.Background(), unique("key"))
	return err
}

func others(s *mg.Session) error {
	_, err := s.Collection("others").Indexes().CreateOne(context.Background(), unique("key"))
	return err
}

// The next test with a schema gets what a new database and the schema would give, whatever
// the test before did; it gets the same database only when that one is as it was.
func TestDatabaseWith_AChangedSchema(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(*mongo.Database) error
		same   bool
	}{
		"documents": {func(db *mongo.Database) error {
			_, err := db.Collection("things").InsertOne(ctx, bson.M{"key": 1})
			return err
		}, true},
		"a collection of its own": {func(db *mongo.Database) error {
			_, err := db.Collection("more").Indexes().CreateOne(ctx, unique("n"))
			return err
		}, true},
		"a validator beside it": {func(db *mongo.Database) error {
			return db.CreateCollection(ctx, "more", options.CreateCollection().SetValidator(bson.M{"n": 2}))
		}, true},
		"the profiler": {func(db *mongo.Database) error {
			return db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err()
		}, true},
		"a view": {func(db *mongo.Database) error {
			return db.CreateView(ctx, "more", "things", mongo.Pipeline{})
		}, false},
		"a time series": {func(db *mongo.Database) error {
			return db.CreateCollection(ctx, "more", options.CreateCollection().SetTimeSeriesOptions(options.TimeSeries().SetTimeField("at")))
		}, false},
		"one more index": {func(db *mongo.Database) error {
			_, err := db.Collection("things").Indexes().CreateOne(ctx, unique("n"))
			return err
		}, false},
		"an index less": {func(db *mongo.Database) error {
			return db.Collection("things").Indexes().DropOne(ctx, "key_1")
		}, false},
		"a collection less": {func(db *mongo.Database) error {
			return db.Collection("things").Drop(ctx)
		}, false},
		"a validator": {func(db *mongo.Database) error {
			return db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "things"}, {Key: "validator", Value: bson.M{"n": 2}}}).Err()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			watch := OwnDatabase(t).Client()
			var had string
			t.Run("before", func(t *testing.T) {
				db := DatabaseWith(t, things).Collection("things").Database()
				had = db.Name()
				require.NoError(t, tc.change(db))
			})
			if tc.same { // something that the test left running
				_, err := watch.Database(had).Collection("things").InsertOne(ctx, bson.M{"key": 1})
				require.NoError(t, err)
			} else {
				require.NotContains(t, names(t, watch), had)
			}
			db := DatabaseWith(t, things).Collection("things").Database()
			require.Equal(t, tc.same, had == db.Name())
			require.NotEqual(t, db.Name(), DatabaseWith(t, things).Collection("things").Database().Name(), "it is in use")
			for _, c := range []string{"things", "more"} {
				n, err := db.Collection(c).CountDocuments(ctx, bson.M{})
				require.NoError(t, err)
				require.Zero(t, n, c)
				_, err = db.Collection(c).InsertMany(ctx, []bson.M{{"n": 1, "key": 1}, {"n": 1, "key": 2}})
				require.NoError(t, err, c)
			}
			_, err := db.Collection("things").InsertOne(ctx, bson.M{"key": 1})
			require.True(t, mongo.IsDuplicateKeyError(err), "the index of the schema is there")
		})
	}
}

// What a test left running may change the schema when the database is already free.
func TestDatabaseWith_ALateChange(t *testing.T) {
	ctx := context.Background()
	watch := OwnDatabase(t).Client()
	var had string
	t.Run("before", func(t *testing.T) { had = DatabaseWith(t, things).Collection("things").Database().Name() })
	_, err := watch.Database(had).Collection("things").Indexes().CreateOne(ctx, unique("n"))
	require.NoError(t, err)
	db := DatabaseWith(t, things).Collection("things").Database()
	require.NotEqual(t, had, db.Name())
	require.NotContains(t, names(t, watch), had)
	_, err = db.Collection("things").InsertMany(ctx, []bson.M{{"n": 1, "key": 1}, {"n": 1, "key": 2}})
	require.NoError(t, err)
}

func TestDatabaseWith_TwoSchemas(t *testing.T) {
	var had string
	t.Run("one", func(t *testing.T) { had = DatabaseWith(t, things).Collection("things").Database().Name() })
	t.Run("another", func(t *testing.T) {
		require.NotEqual(t, had, DatabaseWith(t, others).Collection("others").Database().Name())
	})
	require.Equal(t, had, DatabaseWith(t, things).Collection("things").Database().Name())
}
