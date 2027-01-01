package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// testBoard is what the test train says of the task: all of its commits, or err.
type testBoard struct {
	all  []testtrain.Standing
	err  error
	soon bool
}

func boardOf(t *testing.T, b *testBoard) *mocks.Tests {
	m := mocks.NewTests(t)
	m.EXPECT().Unplanned(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task) (bool, error) { return b.soon, nil }).Maybe()
	m.EXPECT().OfTask(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]testtrain.Standing, error) { return b.all, b.err }).Maybe()
	return m
}

func TestTests_InGetTaskAndBeforeAReview(t *testing.T) {
	sha, other := strings.Repeat("a1", 20), strings.Repeat("b2", 20)
	now := time.Now().UTC()
	done := &testtrain.Job{ID: bson.NewObjectID(), State: testtrain.Passed, CreatedAt: now, StartedAt: &now, EndedAt: &now}
	b := &testBoard{all: []testtrain.Standing{{SHA: sha, Kind: "browser"}, {SHA: sha, Kind: "integration", Job: done}}}
	s := mcpserver.Bare(&mcpserver.Config{Tests: boardOf(t, b), BaseURL: "https://hero.example/", Logger: zap.NewNop()})
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}

	views, open := mcpserver.TaskTestsOf(s, t.Context(), task.ID.Hex())
	require.Len(t, views, 2)
	assert.True(t, open)
	assert.Equal(t, "waiting", views[0].State)
	assert.Equal(t, "https://hero.example/test-jobs/"+done.ID.Hex(), views[1].Output)

	err := mcpserver.CheckTested(s, t.Context(), task, strings.ToUpper(sha))
	require.ErrorContains(t, err, "(browser)")
	require.NoError(t, mcpserver.CheckTested(s, t.Context(), task, other))
	b.all[0].Job = &testtrain.Job{State: testtrain.Broken}
	require.NoError(t, mcpserver.CheckTested(s, t.Context(), task, sha), "nobody can run it: the review goes on by hand")
	_, open = mcpserver.TaskTestsOf(s, t.Context(), task.ID.Hex())
	assert.False(t, open)

	b.all[0].Job = &testtrain.Job{State: testtrain.Failed}
	require.ErrorContains(t, mcpserver.CheckTested(s, t.Context(), task, sha), "tests of this commit failed (browser)")
	require.NoError(t, mcpserver.CheckTested(s, t.Context(), task, other))

	b.soon = true
	require.ErrorContains(t, mcpserver.CheckTested(s, t.Context(), task, other), "not over yet")
	b.soon = false

	b.err = errors.New("the database is away")
	require.Error(t, mcpserver.CheckTested(s, t.Context(), task, sha))
	views, _ = mcpserver.TaskTestsOf(s, t.Context(), task.ID.Hex())
	assert.Empty(t, views)
}
