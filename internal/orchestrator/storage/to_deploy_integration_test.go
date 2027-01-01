//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A merged task with its ok wakes nobody while it waits for the deploy, also when a check
// task has its manual scenario. It does once that check is dropped.
func TestStuck_AMergedTaskWaitsForItsDeploy(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx, now := tenant.Set(context.Background(), tid), utc.Now()
	project, work, check := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	then := now.Add(-time.Hour)
	add := func(id bson.ObjectID, fields bson.M) {
		doc := bson.M{"_id": id, "tenantID": tid, "projectID": project, "createdAt": then, "updatedAt": then}
		for k, v := range fields {
			doc[k] = v
		}
		_, err := ses.Collection("tasks").InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	add(work, bson.M{"key": "DEMO-1", "status": "review", "scenarios": bson.A{bson.M{"id": "S1", "tag": "manual", "text": "look"}}})
	add(check, bson.M{"key": "DEMO-2", "status": "todo", "deferUntil": now.Add(48 * time.Hour), "links": bson.A{bson.M{"kind": "checks", "url": "DEMO-1", "key": "task:" + work.Hex(), "scenarios": bson.A{"S1"}}}})
	head, merge := strings.Repeat("a", 40), strings.Repeat("b", 40)
	_, err := ses.Collection("task_comments").InsertOne(ctx, bson.M{"_id": bson.NewObjectID(), "tenantID": tid, "taskID": work, "type": "review", "createdAt": then, "review": bson.M{"verdict": "ok", "sha": head}})
	require.NoError(t, err)
	records := deliverystore.New(ses)
	require.NoError(t, records.Save(ctx, &deliverymodel.Delivery{TenantID: tid, TaskID: work, TaskKey: "DEMO-1", ProjectID: project,
		Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: merge, OnDefault: true, At: then}},
		PRs:     []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, HeadSHA: head, MergeSHA: merge, At: then}}}))

	unclosed := func() (out []string) {
		all, serr := storage.NewEvents(ses).Stuck(ctx, &orchestrator.StuckQuery{ProjectID: project, ProjectKey: "DEMO", At: now})
		require.NoError(t, serr)
		for i := range all {
			if all[i].Kind == model.EventUnclosed {
				out = append(out, all[i].TaskKey+": "+all[i].Detail)
			}
		}
		return out
	}
	require.Len(t, unclosed(), 1, "no deploy of the repo is known, so none is waited for")

	require.NoError(t, records.Save(ctx, &deliverymodel.Delivery{TenantID: tid, TaskID: check, TaskKey: "DEMO-2", ProjectID: project,
		Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: strings.Repeat("c", 40), OnDefault: true, At: then, ReleasedAt: then}}}))
	require.Empty(t, unclosed())

	_, err = ses.Collection("tasks").UpdateOne(ctx, bson.M{"_id": check}, bson.M{"$set": bson.M{"status": "cancelled"}})
	require.NoError(t, err)
	require.Equal(t, []string{"DEMO-1: Missing is a passing answer to manual scenario S1"}, unclosed())
}
