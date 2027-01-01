package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func TestCheckRoleClose(t *testing.T) {
	task := &taskmodel.Task{Key: "HERO-1"}
	refusal, asked := errx.Conflict("nobody reviewed it"), ""
	rule := mocks.NewReleases(t)
	rule.EXPECT().MayClose(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tk *taskmodel.Task) error {
		asked = tk.Key
		return refusal
	}).Maybe()
	bare := func() *mcpserver.Server { return mcpserver.Bare(&mcpserver.Config{}) }
	s := bare().SetReleases(rule)
	require.ErrorIs(t, mcpserver.CheckRoleClose(s, mcpserver.OrchestratorCtx(), task), refusal)
	assert.Equal(t, "HERO-1", asked)

	asked = ""
	require.NoError(t, mcpserver.CheckRoleClose(s, context.Background(), task), "the owner")
	assert.Empty(t, asked)
	require.Error(t, mcpserver.CheckRoleClose(bare(), mcpserver.OrchestratorCtx(), task), "a server that cannot check")
	require.Error(t, mcpserver.CheckRoleSession(bare(), mcpserver.OrchestratorCtx(), task, "s1"), "nor hands a task out unchecked")
	unread := errors.New("the settings cannot be read")
	noSettings := mocks.NewOrchestrators(t)
	noSettings.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	noSettings.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	noSettings.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	noSettings.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, unread).Once()
	require.ErrorIs(t, mcpserver.CheckRoleSession(bare().SetOrchestrators(noSettings), mcpserver.OrchestratorCtx(), task, "s1"), unread)
	require.NoError(t, mcpserver.CheckRoleSession(bare(), context.Background(), task, "s1"), "the owner")
	require.Error(t, mcpserver.CheckRoleReviewer(bare(), mcpserver.OrchestratorCtx(), task, "s1"), "nor names a reviewer unchecked")
	require.NoError(t, mcpserver.CheckRoleReviewer(bare(), mcpserver.OrchestratorCtx(), task, ""), "a hosted review")
	require.NoError(t, mcpserver.CheckRoleReviewer(bare(), context.Background(), task, "s1"), "the owner")
	require.Error(t, mcpserver.CheckRoleReceiver(bare(), mcpserver.OrchestratorCtx(), task.ProjectID, task, "s1"), "nor writes unchecked")
	require.NoError(t, mcpserver.CheckRoleReceiver(bare(), context.Background(), task.ProjectID, task, "s1"), "the owner")
}
