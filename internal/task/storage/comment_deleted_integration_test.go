//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Only the deleted reports and reviews of that task and tenant, the oldest first.
func TestDeletedWork(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_deleted_work"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	task := bson.NewObjectID()
	add := func(ctx context.Context, tenantID string, of bson.ObjectID, kind string, deleted bool) bson.ObjectID {
		c := &model.Comment{TenantID: tenantID, TaskID: of, Type: kind, Body: "x"}
		require.NoError(t, store.Create(ctx, c))
		if deleted {
			require.NoError(t, store.SoftDelete(ctx, c.ID))
		}
		return c.ID
	}
	report := add(alice, "alice", task, model.CommentReport, true)
	add(alice, "alice", task, model.CommentReport, false)
	add(alice, "alice", task, model.CommentNote, true)
	add(alice, "alice", bson.NewObjectID(), model.CommentReport, true)
	add(bob, "bob", task, model.CommentReport, true)
	review := add(alice, "alice", task, model.CommentReview, true)

	got, err := store.DeletedWork(alice, task)
	require.NoError(t, err)
	var ids []bson.ObjectID
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	require.Equal(t, []bson.ObjectID{report, review}, ids)
}
