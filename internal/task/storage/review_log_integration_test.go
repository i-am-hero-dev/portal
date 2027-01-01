//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

// The verdicts come from their own index in time order; other comments, other
// tenants and verdicts that a merge brought are not read.
func TestFindProjectVerdicts(t *testing.T) {
	t.Parallel()
	ses := dockermongo.OwnDatabase(t)
	comments, tasks := storage.NewCommentMongoStorage(ses, zap.NewNop()), storage.NewMongoStorage(ses, zap.NewNop())
	require.NoError(t, comments.EnsureIndexes(context.Background()))
	pid := bson.NewObjectID()
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	comments.SetTimeFn(func() time.Time { at = at.Add(time.Minute); return at })
	for _, who := range []string{"alice", "bob"} {
		ctx := tenant.Set(context.Background(), who)
		tk := &model.Task{TenantID: who, ProjectID: pid, Key: "DEMO-1", Title: who}
		require.NoError(t, tasks.Create(ctx, tk))
		for _, c := range []*model.Comment{
			{Review: &model.Review{Verdict: model.ReviewBack, Summary: "one"}, Body: "long"},
			{Body: "a note"},
			{Review: &model.Review{Verdict: model.ReviewOK, Summary: "of another task"}, MergedFrom: "DEMO-9"},
			{Review: &model.Review{Verdict: model.ReviewOK, Summary: "two"}},
		} {
			c.TenantID, c.TaskID = who, tk.ID
			require.NoError(t, comments.Create(ctx, c))
		}
	}
	ctx := tenant.Set(context.Background(), "alice")
	var got []*task.ProjectVerdict
	ops := mgtest.Profile(t, ses.Collection("tasks").Database(), "task_comments", func() {
		var err error
		got, err = comments.FindProjectVerdicts(ctx, &task.VerdictQuery{ProjectID: pid, Since: at.Add(-time.Hour), Limit: 10})
		require.NoError(t, err)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, createdAt: -1, _id: -1, taskID: 1")
	require.Len(t, got, 2)
	require.Equal(t, []string{"two", "one"}, []string{got[0].Review.Summary, got[1].Review.Summary})
	require.Equal(t, "alice", got[0].Task.Title)
	require.Empty(t, got[1].Body)
}

// One verdict of the project among thousands of others: however
// many there are, only its own one is read. That is what keeps the request
// within its time; the time itself depends on the machine and is not checked.
func TestFindProjectVerdicts_FewAmongMany(t *testing.T) {
	t.Parallel()
	const others, own = 2000, 1000
	ses := dockermongo.OwnDatabase(t)
	comments, tasks := storage.NewCommentMongoStorage(ses, zap.NewNop()), storage.NewMongoStorage(ses, zap.NewNop())
	ctx := tenant.Set(context.Background(), "alice")
	require.NoError(t, comments.EnsureIndexes(ctx))
	require.NoError(t, tasks.EnsureIndexes(ctx))
	pid, other := bson.NewObjectID(), bson.NewObjectID()
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	long := strings.Repeat("text ", 1000)
	rows, verdicts := make([]any, 0, 2*own), make([]any, 0, others+1)
	for i := range own {
		mine, foreign := bson.NewObjectID(), bson.NewObjectID()
		rows = append(rows,
			bson.M{"_id": mine, "tenantID": "alice", "projectID": pid, "number": i, "key": fmt.Sprintf("DEMO-%d", i), "title": "mine", "status": "todo", "description": long},
			bson.M{"_id": foreign, "tenantID": "alice", "projectID": other, "number": i, "key": fmt.Sprintf("OTHER-%d", i), "title": "foreign", "status": "todo"})
		for n := range others / own {
			verdicts = append(verdicts, bson.M{"tenantID": "alice", "taskID": foreign, "createdAt": now.Add(-time.Duration(i*2+n) * time.Minute), "body": long, "review": bson.M{"verdict": "ok", "summary": "foreign"}})
		}
		if i == 0 { // older than every other one
			verdicts = append(verdicts, bson.M{"tenantID": "alice", "taskID": mine, "createdAt": now.Add(-25 * 24 * time.Hour), "review": bson.M{"verdict": "ok", "summary": "mine"}})
		}
	}
	_, err := ses.Collection("tasks").InsertMany(ctx, rows)
	require.NoError(t, err)
	_, err = ses.Collection("task_comments").InsertMany(ctx, verdicts)
	require.NoError(t, err)

	var got []*task.ProjectVerdict
	ops := mgtest.Profile(t, ses.Collection("tasks").Database(), "task_comments", func() {
		got, err = comments.FindProjectVerdicts(ctx, &task.VerdictQuery{ProjectID: pid, Since: now.Add(-30 * 24 * time.Hour), Limit: 51})
		require.NoError(t, err)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, createdAt: -1, _id: -1, taskID: 1")
	require.Len(t, got, 1)
	require.Equal(t, "DEMO-0", got[0].Task.Key)
	for _, op := range ops {
		require.LessOrEqual(t, op.DocsExamined, int64(1), "verdicts of other projects are not read")
	}
}
