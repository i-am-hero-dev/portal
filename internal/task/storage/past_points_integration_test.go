//go:build integration

package storage_test

import (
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
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

func TestFindPastPoints(t *testing.T) {
	t.Parallel()
	ses := dockermongo.OwnDatabase(t)
	comments, tasks := storage.NewCommentMongoStorage(ses, zap.NewNop()), storage.NewMongoStorage(ses, zap.NewNop())
	alice := tenant.Set(t.Context(), "alice")
	require.NoError(t, comments.EnsureIndexes(alice))
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	comments.SetTimeFn(func() time.Time { at = at.Add(time.Minute); return at })
	pid := bson.NewObjectID()
	add := func(who, key string, project bson.ObjectID) *model.Task {
		tk := &model.Task{TenantID: who, ProjectID: project, Key: key, Title: key}
		require.NoError(t, tasks.Create(tenant.Set(t.Context(), who), tk))
		return tk
	}
	say := func(tk *model.Task, change func(*model.Comment), points ...model.ReviewPoint) {
		c := &model.Comment{TenantID: tk.TenantID, TaskID: tk.ID, Body: "long", Review: &model.Review{Verdict: model.ReviewBack, Summary: "s", SHA: "abcdef12", Repo: "acme/api", Points: points}}
		if change != nil {
			change(c)
		}
		require.NoError(t, comments.Create(tenant.Set(t.Context(), tk.TenantID), c))
	}
	on := func(path, what string) model.ReviewPoint {
		return model.ReviewPoint{Severity: model.SeverityShould, Where: path + ":1", What: what, Path: path}
	}
	mine, other, second := add("alice", "DEMO-1", pid), add("alice", "DEMO-2", pid), add("alice", "DEMO-3", pid)
	say(other, nil, on("a.go", "oldest"), on("b.go", "another file"))
	say(second, nil, on("c/d.go", "newer"), on("a.go", "newer too"))
	again := on("a.go", "still open")
	again.Unfixed = true
	say(second, nil, again)
	say(second, nil, model.ReviewPoint{Severity: model.SeverityShould, Where: "a.go:1", What: "from before, without a path"})
	say(mine, nil, on("a.go", "of the task itself"))
	say(other, func(c *model.Comment) { c.Review.Late = true }, on("a.go", "late"))
	say(other, func(c *model.Comment) { c.Review.Foreign = true }, on("a.go", "foreign"))
	say(other, func(c *model.Comment) { c.MergedFrom = "DEMO-9" }, on("a.go", "merged in"))
	say(other, func(c *model.Comment) { c.DeletedAt = &at }, on("a.go", "deleted"))
	say(other, func(c *model.Comment) { c.Review.Repo = "acme/ui" }, on("a.go", "of another repo"))
	say(other, func(c *model.Comment) { c.Review.Repo = "" }, on("a.go", "of a repo nobody knew"))
	for range 201 {
		say(second, nil, again, on("z.go", "another file"))
	}
	foreign := add("alice", "OTHER-1", bson.NewObjectID())
	for range 201 { // they take no place of the project's own
		say(foreign, nil, on("a.go", "of another project"))
	}
	say(add("bob", "DEMO-1", pid), nil, on("a.go", "of another tenant"))

	q := &task.PastQuery{ProjectID: pid, NotTask: mine.ID, Repo: "Acme/API", Files: []string{"a.go", "c/d.go"}, Limit: 10}
	var got []task.PastPoint
	ops := mgtest.Profile(t, ses.Collection("tasks").Database(), "task_comments", func() {
		var err error
		got, err = comments.FindPastPoints(alice, q)
		require.NoError(t, err)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, review.points.path: 1, createdAt: -1, _id: -1, taskID: 1")
	said := func(points []task.PastPoint) (out []string) {
		for _, p := range points {
			out = append(out, p.TaskKey+" "+p.SHA+" "+p.Point.What)
		}
		return out
	}
	assert.Equal(t, []string{"DEMO-3 abcdef12 newer", "DEMO-3 abcdef12 newer too", "DEMO-2 abcdef12 oldest"}, said(got))

	q.Limit = 1
	got, err := comments.FindPastPoints(alice, q)
	require.NoError(t, err)
	assert.Equal(t, []string{"DEMO-3 abcdef12 newer"}, said(got))
	q.Limit, q.Repo = 10, "acme/ui"
	got, err = comments.FindPastPoints(alice, q)
	require.NoError(t, err)
	assert.Equal(t, []string{"DEMO-2 abcdef12 of another repo"}, said(got))
	q.Repo = ""
	got, err = comments.FindPastPoints(alice, q)
	require.NoError(t, err)
	assert.Empty(t, got)
	q.Repo, q.Files = "acme/api", nil
	got, err = comments.FindPastPoints(alice, q)
	require.NoError(t, err)
	assert.Empty(t, got)
}
