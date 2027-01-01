//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// The indexes of a package database are built once: a build for each test made this package
// the slowest one in the ci of a pull request. A replaced server has a new database.
var packageIndexes sync.Map // *mg.Session to func() error

// packageTasks is the task store on the database that the tests of the package share. A
// test keeps apart from the others by a tenant of runTenant.
func packageTasks(t *testing.T) (*mg.Session, *storage.MongoStorage) {
	t.Helper()
	ses := dockermongo.PackageDatabase(t)
	store := storage.NewMongoStorage(ses, zap.NewNop())
	build, _ := packageIndexes.LoadOrStore(ses, sync.OnceValue(func() error { return store.EnsureIndexes(context.Background()) }))
	require.NoError(t, build.(func() error)())
	return ses, store
}

// runTenant is a tenant of this run of a test: a repeated run finds no rows of the one before.
func runTenant(name string) string { return name + "-" + bson.NewObjectID().Hex() }
