package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/orchestrator"
	orchmocks "iamhero.dev/internal/orchestrator/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
)

// The whole refusal with the production service: the settings are read once, so no later
// failure or edit can change what it says about the limit.
func TestMCP_AssignTask_NoSessionListedReadsTheSettingsOnce(t *testing.T) {
	h := newHandRig(t)
	h.as = asToken(h.orchestratorToken())
	store, events := orchmocks.NewStore(t), orchmocks.NewEvents(t)
	store.EXPECT().Get(mock.Anything, h.project.ID).Return(&orchmodel.Settings{ProjectID: h.project.ID}, nil).Once()
	events.EXPECT().Backs(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Once()
	events.EXPECT().SentBack(mock.Anything, mock.Anything).Return(false, nil).Once()
	events.EXPECT().Steps(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Step{}, nil).Once()
	events.EXPECT().OpenPulls(mock.Anything, h.project.ID).Return(3, nil).Once()
	svc, err := orchsvc.New(&orchsvc.Config{Store: store, Events: events, Facts: orchmocks.NewRunFacts(t),
		Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	h.serve(func(s *mcpserver.Server) { s.WithOrchestrators(svc) })

	text := h.refused("assign_task", toSession("s-codex"))

	assert.Contains(t, text, "3 open pull requests, the limit is 0")
	assert.Contains(t, text, "until the owner lists a session")
}
