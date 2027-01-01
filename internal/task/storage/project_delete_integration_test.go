//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Every task of the project goes, closed ones and subtasks too. Another project
// and another tenant's rows with the same project id stay.
func TestSoftDeleteByProject(t *testing.T) {
	t.Parallel()
	ses := dockermongo.SharedSession(t, "test_delete_by_project")
	store := storage.NewMongoStorage(ses, zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	gone, kept := bson.NewObjectID(), bson.NewObjectID()
	add := func(ctx context.Context, key string, project bson.ObjectID, status string, parent *bson.ObjectID) bson.ObjectID {
		row := &model.Task{TenantID: tenant.Get(ctx), ProjectID: project, Key: key, Title: key, Status: status, ParentTaskID: parent}
		require.NoError(t, store.Create(ctx, row))
		return row.ID
	}
	top := add(alice, "GONE-1", gone, "review", nil)
	add(alice, "GONE-2", gone, "someday", nil)
	add(alice, "GONE-3", gone, "done", nil)
	add(alice, "GONE-4", gone, "todo", &top)
	add(alice, "KEPT-1", kept, "review", nil)
	add(bob, "GONE-1", gone, "review", nil)

	before := add(alice, "GONE-5", gone, "todo", nil)
	require.NoError(t, store.SoftDelete(alice, before))
	deletedAt := func() time.Time {
		var row model.Task
		require.NoError(t, ses.Collection("tasks").FindOne(alice, bson.M{"_id": before}).Decode(&row))
		return *row.DeletedAt
	}
	was := deletedAt()
	time.Sleep(2 * time.Millisecond) // Mongo keeps milliseconds

	for range 2 { // a project without tasks is no error
		require.NoError(t, store.SoftDeleteByProject(alice, gone))
	}
	assert.Equal(t, was, deletedAt(), "deleted before: it keeps its time")
	keys := func(ctx context.Context) []string {
		rows, err := store.FindWorkingSet(ctx, utc.Now().AddDate(-1, 0, 0))
		require.NoError(t, err)
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.Key)
		}
		return out
	}
	assert.Equal(t, []string{"KEPT-1"}, keys(alice))
	assert.Equal(t, []string{"GONE-1"}, keys(bob))
	_, err := store.FindByKey(alice, "GONE-3")
	require.ErrorIs(t, err, task.ErrTaskNotFound, "an old key opens nothing")
	all, err := store.FindAllByProjectID(alice, gone)
	require.NoError(t, err)
	assert.Empty(t, all)
}
