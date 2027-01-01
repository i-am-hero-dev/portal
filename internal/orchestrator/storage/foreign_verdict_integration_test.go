//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A verdict at a commit that is not work of the task wakes nobody.
func TestEvents_AForeignVerdictIsNone(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx, now := tenant.Set(context.Background(), tid), utc.Now()
	project, task := bson.NewObjectID(), bson.NewObjectID()
	_, err := ses.Collection("tasks").InsertOne(ctx, bson.M{"_id": task, "tenantID": tid, "projectID": project, "key": "DEMO-1", "status": "review", "createdAt": now.Add(-time.Hour), "updatedAt": now.Add(-time.Hour)})
	require.NoError(t, err)
	say := func(review bson.M) {
		_, err = ses.Collection("task_comments").InsertOne(ctx, bson.M{"_id": bson.NewObjectID(), "tenantID": tid, "taskID": task, "type": "review", "createdAt": now, "review": review})
		require.NoError(t, err)
	}
	verdicts := func() (n int) {
		all, rerr := storage.NewEvents(ses).Between(ctx, &orchestrator.EventQuery{ProjectID: project, ProjectKey: "DEMO", Since: now.Add(-time.Minute), Until: now.Add(time.Minute)})
		require.NoError(t, rerr)
		for i := range all {
			if all[i].Kind == model.EventVerdict {
				n++
			}
		}
		return n
	}
	say(bson.M{"verdict": "back", "late": true, "foreign": true})
	require.Zero(t, verdicts())
	say(bson.M{"verdict": "back"})
	require.Equal(t, 1, verdicts())
}
