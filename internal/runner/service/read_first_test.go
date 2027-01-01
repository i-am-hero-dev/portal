package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
)

// reads names what the agent reads first after the key of the task.
func reads(t *testing.T) *svcmocks.ReadFirst {
	t.Helper()
	m := svcmocks.NewReadFirst(t)
	m.EXPECT().For(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, task *taskmodel.Task) (string, error) {
		return "read " + task.Key, nil
	})
	return m
}

func TestApplyReadFirst(t *testing.T) {
	task := &taskmodel.Task{Key: "DEMO-9"}
	s := &Runs{}
	none := &model.Run{Mode: model.ModeAuto}
	require.NoError(t, s.applyReadFirst(t.Context(), task, none))
	assert.Empty(t, none.ReadFirst)

	s.SetReadFirst(reads(t))
	for name, r := range map[string]*model.Run{
		"auto":         {Mode: model.ModeAuto},
		"hands-on":     {Mode: model.ModeHandsOn},
		"started copy": {Mode: model.ModeAuto, Start: &model.RunStart{Prompt: "go on"}},
	} {
		require.NoError(t, s.applyReadFirst(t.Context(), task, r), name)
		assert.Equal(t, "read DEMO-9", r.ReadFirst, name)
	}
	codex := &model.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline}
	require.NoError(t, s.applyReadFirst(t.Context(), task, codex))
	assert.Equal(t, readfirst.WithoutTools, codex.ReadFirst)
	assert.Contains(t, codex.ReadFirst, ".claude/skills/state-change/SKILL.md")
	assert.NotContains(t, codex.ReadFirst, "get_task")
	for name, r := range map[string]*model.Run{
		"test":          {Mode: "test"},
		"codex review":  {Mode: model.ModeAuto, Pipeline: model.CodexPipeline, ReviewTasks: []string{"DEMO-1"}},
		"commit review": {Mode: model.ModeAuto, CommitReview: &model.CommitReview{}},
		"epic review":   {Mode: model.ModeAuto, ReviewTasks: []string{"DEMO-1"}},
		"orchestrator":  {Mode: model.ModeAuto, Orchestrator: &model.OrchestratorJob{}},
		"in a folder":   {Mode: model.ModeHandsOn, Start: &model.RunStart{Folder: "/w"}},
	} {
		require.NoError(t, s.applyReadFirst(t.Context(), task, r), name)
		assert.Empty(t, r.ReadFirst, name)
	}

	broken := svcmocks.NewReadFirst(t)
	broken.EXPECT().For(mock.Anything, task).Return("", errors.New("db down"))
	s.SetReadFirst(broken)
	require.Error(t, s.applyReadFirst(t.Context(), task, &model.Run{Mode: model.ModeAuto}))
}
