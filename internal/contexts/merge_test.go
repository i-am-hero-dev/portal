package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/tenant"
)

// TestMerge_RetagsTenantOnly: merge disk into computer writes to the tenant's
// tasks only, adds computer before it pulls disk, and deletes disk.
func TestMerge_RetagsTenantOnly(t *testing.T) {
	f := setup(t)
	f.missing("computer")
	f.listed()
	f.inserted()
	_, err := f.svc.Create(f.ctx, "computer", computer.Description)
	require.NoError(t, err)
	person := tenant.Set(context.Background(), "t1")
	f.missing("disk")
	f.inserted()
	require.NoError(t, f.svc.Ensure(person, "disk"))
	disk := contexts.Context{Name: "disk", NeedsDescription: true}

	f.found(disk)
	f.missing("nope")
	_, err = f.svc.Merge(f.ctx, "t1", "disk", "nope")
	require.Error(t, err, "into must exist")

	plain := bson.D{{Key: "key", Value: "disk"}, {Key: "value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}
	filter := bson.D{{Key: "tenantID", Value: "t1"}, {Key: "tags", Value: bson.D{{Key: "$elemMatch", Value: plain}}}}
	nextRev := bson.E{Key: "$inc", Value: bson.D{{Key: "rev", Value: 1}}}
	var updates []any
	f.found(disk)
	f.found(computer)
	f.tasks.EXPECT().UpdateMany(mock.Anything, filter, mock.Anything).
		Run(func(_ context.Context, _, update any, _ ...options.Lister[options.UpdateManyOptions]) {
			updates = append(updates, update)
		}).
		Return(&mongo.UpdateResult{ModifiedCount: 2}, nil).Times(2)
	f.rows.EXPECT().DeleteOne(mock.Anything, bson.D{{Key: "tenantID", Value: "t1"}, {Key: "name", Value: "disk"}}).
		Return(&mongo.DeleteResult{DeletedCount: 1}, nil).Once()
	n, err := f.svc.Merge(f.ctx, "t1", "disk", "computer")
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
	assert.Equal(t, []any{
		bson.D{{Key: "$addToSet", Value: bson.D{{Key: "tags", Value: bson.D{{Key: "key", Value: "computer"}}}}}, nextRev},
		bson.D{{Key: "$pull", Value: bson.D{{Key: "tags", Value: plain}}}, nextRev},
	}, updates)

	f.missing("disk")
	ok, err := f.svc.Exists(f.ctx, "disk")
	require.NoError(t, err)
	assert.False(t, ok)
}

// TestContextCleanup_Migration: version 30 stays registered but changes
// nothing: its tag lists were the hosted instance's own data (HERO-321).
func TestContextCleanup_Migration(t *testing.T) {
	m := migrations.ContextCleanup(nil) // no database: it must not reach one
	assert.Equal(t, 30, m.Version)
	require.NoError(t, m.Up(context.Background()))
}
