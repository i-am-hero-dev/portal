//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/mergeclose/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// A task closed between the read of the tasks and of their deliveries, or a deploy taken
// back after it, is not counted with what was read before.
func TestCensus_OneCutoff(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, change := range map[string]struct {
		after, coll string
		update      bson.D
		open        int
	}{
		"closed":      {"tasks", "tasks", bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: "done"}}}}, 0},
		"rolled back": {"task_deliveries", "task_deliveries", bson.D{{Key: "$unset", Value: bson.D{{Key: "commits.0.releasedAt", Value: ""}}}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			ses, ctx := dockermongo.OwnDatabase(t), t.Context()
			task, project := bson.NewObjectID(), bson.NewObjectID()
			insert := func(coll string, doc bson.M) {
				_, err := ses.Collection(coll).InsertOne(ctx, doc)
				require.NoError(t, err)
			}
			insert("tasks", bson.M{"_id": task, "tenantID": "alice", "key": "DEMO-1", "status": "review"})
			insert("release_lines", bson.M{"tenantID": "alice", "projectID": project, "repo": "acme/app"})
			insert("task_deliveries", bson.M{
				"tenantID": "alice", "taskID": task, "taskKey": "DEMO-1", "projectID": project,
				"prs":     bson.A{bson.M{"repo": "acme/app", "number": 1, "state": "merged", "headSHA": head, "mergeSHA": "m1"}},
				"commits": bson.A{bson.M{"repo": "acme/app", "sha": "m1", "onDefault": true, "releasedAt": at}},
			})
			insert("task_comments", bson.M{
				"tenantID": "alice", "taskID": task, "createdAt": at,
				"review": bson.M{"verdict": "ok", "sha": head},
			})
			reader := &storage.CensusReader{Session: ses}
			before, err := reader.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, before.Eligible, "%+v", before)

			changed, reads := false, 0
			reader.AfterFind = func(ctx context.Context, coll string) {
				if coll == "tasks" {
					reads++
				}
				if coll == change.after && !changed {
					changed = true
					_, err := ses.Collection(change.coll).UpdateOne(ctx, bson.D{{Key: "tenantID", Value: "alice"}}, change.update)
					require.NoError(t, err)
				}
			}
			got, err := mergeclose.Count(ctx, reader.Read, func() time.Time { return at }, 3)

			require.NoError(t, err)
			assert.Equal(t, change.open, got.Open)
			assert.Empty(t, got.Merged)
			assert.Zero(t, got.Eligible)
			assert.Equal(t, at, got.At)
			assert.Equal(t, 3, reads, "the first read differs from the two after it")
		})
	}
}

// A back decided before an ok and stored after it does not hide the ok, and a pull request
// that never came to the default branch is no evidence.
func TestCensus_TheRulesOfAClose(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ses, ctx := dockermongo.OwnDatabase(t), t.Context()
	task := bson.NewObjectID()
	insert := func(coll string, doc bson.M) {
		_, err := ses.Collection(coll).InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	insert("tasks", bson.M{"_id": task, "tenantID": "alice", "key": "DEMO-1", "status": "review"})
	insert("task_deliveries", bson.M{
		"tenantID": "alice", "taskID": task, "taskKey": "DEMO-1",
		"prs": bson.A{
			bson.M{"repo": "acme/app", "number": 1, "state": "merged", "headSHA": head, "mergeSHA": "m1"},
			bson.M{"repo": "acme/app", "number": 2, "state": "merged", "headSHA": "ff", "base": "side", "mergeSHA": "m2"},
		},
		"commits": bson.A{bson.M{"repo": "acme/app", "sha": "m1", "onDefault": true, "releasedAt": at}},
	})
	review := func(verdict, sha string, decided, stored time.Duration) {
		insert("task_comments", bson.M{
			"tenantID": "alice", "taskID": task, "createdAt": at.Add(stored),
			"review": bson.M{"verdict": verdict, "sha": sha, "decidedAt": at.Add(decided)},
		})
	}
	review("back", "", time.Minute, 3*time.Minute)
	review("ok", head, 2*time.Minute, 2*time.Minute)

	got, err := (&storage.CensusReader{Session: ses}).Read(ctx)

	require.NoError(t, err)
	require.Len(t, got.Merged, 1)
	assert.Equal(t, []mergeclose.HeadReview{{Pull: "acme/app#1", Head: head}}, got.Merged[0].Pulls)
	assert.Equal(t, 1, got.Eligible)
}

// A hosted ok after the back of a session is no proper review of the merged head.
func TestCensus_AStandingBack(t *testing.T) {
	const head = "0123456789abcdef0123456789abcdef01234567"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ses, ctx := dockermongo.OwnDatabase(t), t.Context()
	task := bson.NewObjectID()
	insert := func(coll string, doc bson.M) {
		_, err := ses.Collection(coll).InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	insert("tasks", bson.M{"_id": task, "tenantID": "alice", "key": "DEMO-1", "status": "review"})
	insert("task_deliveries", bson.M{
		"tenantID": "alice", "taskID": task, "taskKey": "DEMO-1",
		"prs":     bson.A{bson.M{"repo": "acme/app", "number": 1, "state": "merged", "headSHA": head, "mergeSHA": "m1"}},
		"commits": bson.A{bson.M{"repo": "acme/app", "sha": "m1", "onDefault": true, "releasedAt": at}},
	})
	for i, v := range []bson.M{{"authorID": "t#codex-1", "authorType": "agent", "verdict": "back"}, {"authorID": "reviewer", "authorType": "system", "verdict": "ok"}} {
		insert("task_comments", bson.M{
			"tenantID": "alice", "taskID": task, "createdAt": at.Add(time.Duration(i) * time.Minute), "authorID": v["authorID"],
			"authorType": v["authorType"], "review": bson.M{"verdict": v["verdict"], "sha": head},
		})
	}

	got, err := (&storage.CensusReader{Session: ses}).Read(ctx)

	require.NoError(t, err)
	require.Len(t, got.Merged, 1)
	require.Len(t, got.Merged[0].Pulls, 1)
	assert.Contains(t, got.Merged[0].Pulls[0].Why, "sent this commit back")
}
