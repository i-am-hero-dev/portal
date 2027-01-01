package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestMayStartNew(t *testing.T) {
	broken := errors.New("no primary")
	for name, c := range map[string]struct {
		priority string
		step     orchestrator.Step
		sessions []string
		pulls    int
		countErr error
		want     string
	}{
		"below":             {sessions: []string{"a"}, pulls: 1},
		"at the limit":      {sessions: []string{"a"}, pulls: 2, want: "2 open pull requests, the limit is 2"},
		"above":             {sessions: []string{"a"}, pulls: 5, want: "5 open pull requests, the limit is 2"},
		"no session listed": {pulls: 3, want: "3 open pull requests, the limit is 0 (two for each session listed for tasks, and none is listed)"},
		"cannot be counted": {sessions: []string{"a"}, countErr: broken, want: "cannot be counted, and its limit is 2"},
		"critical":          {priority: taskmodel.PriorityCritical, pulls: 9},
		"approved":          {step: orchestrator.StepApproved, pulls: 9},
		"back with an open": {step: orchestrator.StepOpenPR, pulls: 9},
		"a text sent back":  {step: orchestrator.StepText, pulls: 9},
	} {
		t.Run(name, func(t *testing.T) {
			task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", Priority: c.priority}
			store, events := mocks.NewStore(t), mocks.NewEvents(t)
			held := len(c.sessions) > 0 || c.want != "" // else neither the settings nor the count are read
			if held {
				store.EXPECT().Get(mock.Anything, task.ProjectID).Return(&model.Settings{ProjectID: task.ProjectID, Sessions: c.sessions}, nil).Once()
			}
			events.EXPECT().Steps(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Step{task.ID: c.step}, nil).Maybe()
			if held {
				events.EXPECT().OpenPulls(mock.Anything, task.ProjectID).Return(c.pulls, c.countErr).Once()
			}
			svc, err := service.New(&service.Config{Store: store, Events: events, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()})
			require.NoError(t, err)

			err = svc.MayStartNew(t.Context(), task)

			if c.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
		})
	}
}
