package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Only the tasks of a deleted project are deleted, at the time the project was;
// one deleted before keeps its own time, also after a second run.
func TestTasksOfDeletedProjects(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()

	gone, live, null := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	before, at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_, err := ses.Collection("projects").InsertMany(ctx, []any{
		bson.M{"tenantID": "alice", "_id": gone, "deletedAt": at}, bson.M{"tenantID": "alice", "_id": live}, bson.M{"tenantID": "alice", "_id": null, "deletedAt": nil},
	})
	require.NoError(t, err)
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		bson.M{"tenantID": "alice", "_id": "left", "projectID": gone}, bson.M{"tenantID": "alice", "_id": "left, null", "projectID": gone, "deletedAt": nil},
		bson.M{"tenantID": "alice", "_id": "deleted before", "projectID": gone, "deletedAt": before},
		bson.M{"tenantID": "alice", "_id": "live", "projectID": live}, bson.M{"tenantID": "alice", "_id": "null", "projectID": null},
	})
	require.NoError(t, err)
	want := map[string]*time.Time{"left": &at, "left, null": &at, "deleted before": &before, "live": nil, "null": nil}
	for range 2 {
		require.NoError(t, migrations.TasksOfDeletedProjects(ses, zap.NewNop()).Up(ctx))
		for id, deleted := range want {
			var got struct {
				DeletedAt *time.Time `bson:"deletedAt"`
			}
			require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.M{"_id": id}).Decode(&got))
			if deleted == nil {
				assert.Nil(t, got.DeletedAt, id)
			} else if assert.NotNil(t, got.DeletedAt, id) {
				assert.True(t, deleted.Equal(*got.DeletedAt), id)
			}
		}
	}
}
