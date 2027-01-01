package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The runs line of the task page reads the task once for all its facts.
func TestRuns_TaskFacts_LoadsTheTaskOnce(t *testing.T) {
	tk := &taskmodel.Task{
		ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(),
		Tags:   []taskmodel.TagPair{{Key: "agent"}},
		Source: &taskmodel.Source{Kind: "email"},
	}
	once := svcmocks.NewTasks(t)
	once.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil).Once()
	s, err := NewRuns(RunConfig{Runs: newCreatedRuns(t).store, Tasks: once, Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)

	f, err := s.TaskFacts(context.Background(), tk.ID)
	require.NoError(t, err)
	assert.Equal(t, tk.ProjectID, f.ProjectID)
	assert.True(t, f.ForAgent)
	assert.Equal(t, "email", f.Source)
	assert.False(t, f.Check)
}
