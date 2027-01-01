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

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// The last link of a task is removed while no sync can start: its copy goes at once
// and counts toward the plan no more.
func TestStarter_LastLinkRemovedWhileNoReadStarts(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tk, tasks := chart(ctx, t, s, ses)
	setLinks(ctx, t, ses, tk.ID)
	start := &repofile.Starter{TC: noTemporal(t, func() {}), Queue: "q", Store: s, Tasks: tasks}
	require.ErrorContains(t, start.OnLinkFiles(ctx, tk.ID, nil), "temporal is down")
	files, err := s.List(ctx, tk.ID)
	require.NoError(t, err)
	assert.Empty(t, files)
	used, err := s.StorageUsed(ctx, []string{"alice"})
	require.NoError(t, err)
	assert.Zero(t, used)
}

// afterLook changes the task right after somebody read it for the first time.
func afterLook(t *testing.T, tasks repofile.Tasks, change func()) *mocks.Tasks {
	t.Helper()
	m, looks := mocks.NewTasks(t), 0
	m.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		got, err := tasks.FindByID(ctx, id)
		if looks++; looks == 1 {
			change()
		}
		return got, err
	})
	return m
}

// The link comes back between the look at the task and the drop, which takes its copy:
// the task says that it is not read, and does not wait for ever.
func TestStarter_LinkAddedAgainDuringTheDrop(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tk, tasks := chart(ctx, t, s, ses)
	setLinks(ctx, t, ses, tk.ID)
	look := afterLook(t, tasks, func() { setLinks(ctx, t, ses, tk.ID, tk.Links...) })
	start := &repofile.Starter{TC: noTemporal(t, func() {}), Queue: "q", Store: s, Tasks: look}
	require.ErrorContains(t, start.OnLinkFiles(ctx, tk.ID, nil), "temporal is down")
	files, err := s.List(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Contains(t, files[0].Problem, "did not start")
}

// A link is removed while its file is read, and the sync that this asks for cannot
// start: the bytes that come after it do not stay.
func TestSync_LinkRemovedDuringTheRead(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tk, tasks := chart(ctx, t, s, ses)
	require.NoError(t, s.Keep(ctx, tk.ID, nil))
	one, asked := oneFile(t)
	gh := slow(t, one, func() { setLinks(ctx, t, ses, tk.ID) })
	a := &repofile.Activity{
		GitHub: gh, Tasks: tasks, Files: s, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	require.NoError(t, a.Sync(ctx, repofile.Input{TenantID: "alice", TaskID: tk.ID.Hex()}))
	require.Equal(t, 1, *asked)
	used, err := s.StorageUsed(ctx, []string{"alice"})
	require.NoError(t, err)
	assert.Zero(t, used)
}

// While a removal fails to start, another edit adds a file and queues its sync. The note
// of the failed start comes before that sync, which reads the file all the same.
func TestStarter_LinkAddedAndQueuedDuringTheDrop(t *testing.T) {
	s, ses := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	tk, tasks := chart(ctx, t, s, ses)
	setLinks(ctx, t, ses, tk.ID)
	look := afterLook(t, tasks, func() { setLinks(ctx, t, ses, tk.ID, fileLink("b.txt")) })
	start := &repofile.Starter{TC: noTemporal(t, func() {}), Queue: "q", Store: s, Tasks: look}
	require.ErrorContains(t, start.OnLinkFiles(ctx, tk.ID, nil), "temporal is down")
	files, err := s.List(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Contains(t, files[0].Problem, "did not start", "the test wants the note before the sync")

	gh, asked := oneFile(t)
	a := &repofile.Activity{
		GitHub: gh, Tasks: tasks, Files: s, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	for range 2 {
		require.NoError(t, a.Sync(ctx, repofile.Input{TenantID: "alice", TaskID: tk.ID.Hex()}))
	}
	files, err = s.List(ctx, tk.ID)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.True(t, files[0].Ready(), files[0].Problem)
	assert.Equal(t, 1, *asked, "read once")
}
