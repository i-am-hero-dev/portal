//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/tenant"
)

// slow does meanwhile before GitHub answers.
func slow(t *testing.T, one *mocks.GitHub, meanwhile func()) *mocks.GitHub {
	t.Helper()
	gh := mocks.NewGitHub(t)
	gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, use *ghinstall.Use, repo, sha, path string) (*repofile.Read, error) {
			meanwhile()
			return one.ReadAt(ctx, use, repo, sha, path)
		})
	return gh
}

// The project is deleted while GitHub has not answered yet, and its sweep ends
// first: it finds no file of the task. The bytes that come after it do not stay.
func TestSync_ProjectDeletedDuringTheRead(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tasks := taskstore.NewMongoStorage(ses, zap.NewNop())
	tk := &model.Task{
		ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Chart", Status: model.StatusTodo,
		Links: []model.Link{fileLink("a.txt")},
	}
	_, err := ses.Collection("tasks").InsertOne(ctx, tk)
	require.NoError(t, err)
	one, asked := oneFile(t)
	var meanwhile func()
	gh := slow(t, one, func() { meanwhile() })
	a := &repofile.Activity{
		GitHub: gh, Tasks: tasks, Files: s, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	meanwhile = func() {
		require.NoError(t, tasks.SoftDeleteByProject(ctx, tk.ProjectID))
		require.NoError(t, a.Sync(ctx, repofile.Input{TenantID: "alice"}))
	}
	require.NoError(t, a.Sync(ctx, repofile.Input{TenantID: "alice", TaskID: tk.ID.Hex()}))
	require.Equal(t, 1, *asked)
	ids, err := s.TaskIDs(ctx)
	require.NoError(t, err)
	assert.Empty(t, ids)
	used, err := s.StorageUsed(ctx, []string{"alice"})
	require.NoError(t, err)
	assert.Zero(t, used)
}

// The read does not start, and the project is deleted and swept before that is
// noted. The note of a task that is still there stays.
func TestStarter_ProjectDeletedDuringAStartThatFails(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tasks := taskstore.NewMongoStorage(ses, zap.NewNop())
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Chart", Status: model.StatusTodo, Links: []model.Link{fileLink("a.svg")}}
	added := model.FileKeys(tk.Links)
	_, err := ses.Collection("tasks").InsertOne(ctx, tk)
	require.NoError(t, err)
	during := func() {}
	start := &repofile.Starter{TC: noTemporal(t, func() { during() }), Queue: "q", Store: s, Tasks: tasks}
	require.ErrorContains(t, start.OnLinkFiles(ctx, tk.ID, added), "temporal is down")
	ids, err := s.TaskIDs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{tk.ID}, ids)

	during = func() {
		require.NoError(t, tasks.SoftDeleteByProject(ctx, tk.ProjectID))
		require.NoError(t, (&repofile.Activity{Tasks: tasks, Files: s, Log: zap.NewNop()}).Sync(ctx, repofile.Input{TenantID: "alice"}))
	}
	require.ErrorContains(t, start.OnLinkFiles(ctx, tk.ID, added), "temporal is down")
	ids, err = s.TaskIDs(ctx)
	require.NoError(t, err)
	assert.Empty(t, ids)
}

// A task is deleted while no read can start: its files go at once, also when the
// request has ended.
func TestStarter_TaskDeletedWhileNoReadStarts(t *testing.T) {
	s, ses := newStore(t)
	ctx, id := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	require.NoError(t, s.Save(ctx, file(id, "a.svg"), []byte("data")))
	ended, end := context.WithCancel(ctx)
	start := &repofile.Starter{TC: noTemporal(t, end), Queue: "q", Store: s, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop())}
	require.ErrorContains(t, start.OnLinkFiles(ended, id, nil), "temporal is down")
	ids, err := s.TaskIDs(ctx)
	require.NoError(t, err)
	assert.Empty(t, ids)
	used, err := s.StorageUsed(ctx, []string{"alice"})
	require.NoError(t, err)
	assert.Zero(t, used)
}
