package seed_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

var (
	clientOnce sync.Once
	testClient *mongo.Client
	clientErr  error
	testDBName = "test_seed"
)

// client connects to the shared Mongo container on first use (HERO-291);
// the test is skipped without Docker.
func client(t *testing.T) *mongo.Client {
	t.Helper()
	uri := dockermongo.SharedURI(t)
	clientOnce.Do(func() { testClient, clientErr = mongo.Connect(options.Client().ApplyURI(uri)) })
	require.NoError(t, clientErr)
	return testClient
}

// TestMain closes the client and the shared container if a test used them.
func TestMain(m *testing.M) {
	code := m.Run()
	if testClient != nil {
		_ = testClient.Disconnect(context.Background())
	}
	dockermongo.StopShared()
	os.Exit(code)
}

func migrationsColl(t *testing.T) *mongo.Collection {
	t.Helper()
	db := client(t).Database(testDBName + "_" + t.Name())
	coll := db.Collection("migrations")
	_ = coll.Drop(context.Background())
	return coll
}

func TestRunner_Run_ExecutesPendingMigrations(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	var executed []int
	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 2, Description: "second",
		Up: func(ctx context.Context) error { executed = append(executed, 2); return nil },
	})
	runner.Register(seed.Migration{
		Version: 1, Description: "first",
		Up: func(ctx context.Context) error { executed = append(executed, 1); return nil },
	})

	require.NoError(t, runner.Run(ctx))
	assert.Equal(t, []int{1, 2}, executed, "migrations should run in version order")

	count, err := coll.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestRunner_Run_SkipsAppliedMigrations(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	// Run first time
	runner1 := seed.NewRunner(zap.NewNop(), coll)
	runner1.Register(seed.Migration{
		Version: 1, Description: "first",
		Up: func(ctx context.Context) error { return nil },
	})
	require.NoError(t, runner1.Run(ctx))

	// Run second time with additional migration
	var executed []int
	runner2 := seed.NewRunner(zap.NewNop(), coll)
	runner2.Register(seed.Migration{
		Version: 1, Description: "first",
		Up: func(ctx context.Context) error { executed = append(executed, 1); return nil },
	})
	runner2.Register(seed.Migration{
		Version: 2, Description: "second",
		Up: func(ctx context.Context) error { executed = append(executed, 2); return nil },
	})
	require.NoError(t, runner2.Run(ctx))

	assert.Equal(t, []int{2}, executed, "should only run the new migration")
}

func TestRunner_Run_HaltsOnFailure(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	errBoom := errors.New("boom")
	var executed []int

	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 1, Description: "ok",
		Up: func(ctx context.Context) error { executed = append(executed, 1); return nil },
	})
	runner.Register(seed.Migration{
		Version: 2, Description: "fail",
		Up: func(ctx context.Context) error { return errBoom },
	})
	runner.Register(seed.Migration{
		Version: 3, Description: "never",
		Up: func(ctx context.Context) error { executed = append(executed, 3); return nil },
	})

	err := runner.Run(ctx)
	require.Error(t, err)
	assert.ErrorIs(t, err, errBoom)
	assert.Equal(t, []int{1}, executed, "should not run migration 3")
}

func TestRunner_Run_RecordsFailedMigration(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 1, Description: "fail",
		Up: func(ctx context.Context) error { return errors.New("bad thing") },
	})

	err := runner.Run(ctx)
	require.Error(t, err)

	// Verify failure record was persisted
	var record bson.M
	require.NoError(t, coll.FindOne(ctx, bson.D{{Key: "version", Value: 1}}).Decode(&record))
	assert.Equal(t, "failed", record["status"])
	assert.Equal(t, "bad thing", record["error"])
	assert.NotEmpty(t, record["duration"])
}

func TestRunner_Run_TracksDuration(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 1, Description: "fast",
		Up: func(ctx context.Context) error { return nil },
	})

	require.NoError(t, runner.Run(ctx))

	var record bson.M
	require.NoError(t, coll.FindOne(ctx, bson.D{{Key: "version", Value: 1}}).Decode(&record))
	assert.Equal(t, "success", record["status"])
	assert.NotEmpty(t, record["duration"])
	assert.NotNil(t, record["appliedAt"])
}

func TestRunner_Run_MultiDatabaseMigrations(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	var executed []string
	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 1, Description: "mongo", Database: "mongodb",
		Up: func(ctx context.Context) error { executed = append(executed, "mongodb"); return nil },
	})
	runner.Register(seed.Migration{
		Version: 2, Description: "neo", Database: "neo4j",
		Up: func(ctx context.Context) error { executed = append(executed, "neo4j"); return nil },
	})
	runner.Register(seed.Migration{
		Version: 3, Description: "redis", Database: "redis",
		Up: func(ctx context.Context) error { executed = append(executed, "redis"); return nil },
	})

	require.NoError(t, runner.Run(ctx))
	assert.Equal(t, []string{"mongodb", "neo4j", "redis"}, executed)

	// Verify database field is recorded
	var record bson.M
	require.NoError(t, coll.FindOne(ctx, bson.D{{Key: "version", Value: 2}}).Decode(&record))
	assert.Equal(t, "neo4j", record["database"])
}

func TestRunner_Run_FailedMigrationCanBeRetried(t *testing.T) {
	coll := migrationsColl(t)
	ctx := context.Background()

	attempt := 0
	runner := seed.NewRunner(zap.NewNop(), coll)
	runner.Register(seed.Migration{
		Version: 1, Description: "retry",
		Up: func(ctx context.Context) error {
			attempt++
			if attempt == 1 {
				return errors.New("transient")
			}
			return nil
		},
	})

	// First run fails
	require.Error(t, runner.Run(ctx))

	// Second run succeeds (failed records are not counted as applied)
	require.NoError(t, runner.Run(ctx))

	count, err := coll.CountDocuments(ctx, bson.D{{Key: "version", Value: 1}})
	require.NoError(t, err)
	assert.Equal(t, int64(2), count, "should have both failed and success records")
}
