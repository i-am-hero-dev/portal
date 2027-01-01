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
	"iamhero.dev/internal/orchestrator/service"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The store expects no call: the settings are not read again, so the limit stays 0.
func TestMayStartNewUnlisted(t *testing.T) {
	broken := errors.New("no primary")
	for name, c := range map[string]struct {
		step              orchestrator.Step
		stepErr, countErr error
		want              []string
	}{
		"new work":            {want: []string{"3 open pull requests, the limit is 0", "until the owner lists a session"}},
		"approved":            {step: orchestrator.StepApproved},
		"the step is unread":  {stepErr: broken, want: []string{"3 open pull requests, the limit is 0", "The next step of DEMO-1 cannot be read", "until the owner lists a session"}},
		"the count is unread": {countErr: broken, want: []string{"cannot be counted, the limit is 0", "until the owner lists a session"}},
	} {
		t.Run(name, func(t *testing.T) {
			task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1"}
			events := mocks.NewEvents(t)
			events.EXPECT().Steps(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Step{task.ID: c.step}, c.stepErr).Once()
			if c.want != nil {
				events.EXPECT().OpenPulls(mock.Anything, task.ProjectID).Return(3, c.countErr).Once()
			}
			svc, err := service.New(&service.Config{Store: mocks.NewStore(t), Events: events, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()})
			require.NoError(t, err)

			err = svc.MayStartNewUnlisted(t.Context(), task)

			if c.want == nil {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range c.want {
				assert.Contains(t, err.Error(), want)
			}
		})
	}
}

func TestMayStartNew_NamesTheStepThatCannotBeRead(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1"}
	events := mocks.NewEvents(t)
	events.EXPECT().Steps(mock.Anything, mock.Anything).Return(nil, errors.New("no primary")).Once()
	svc, err := service.New(&service.Config{Store: mocks.NewStore(t), Events: events, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()})
	require.NoError(t, err)

	require.ErrorContains(t, svc.MayStartNew(t.Context(), task), "the next step of DEMO-1 cannot be read")
}

func TestMayStartNew_NamesTheSettingsThatCannotBeRead(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1"}
	store, events := mocks.NewStore(t), mocks.NewEvents(t)
	events.EXPECT().Steps(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Step{}, nil).Once()
	store.EXPECT().Get(mock.Anything, task.ProjectID).Return(nil, errors.New("no primary")).Once()
	svc, err := service.New(&service.Config{Store: store, Events: events, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()})
	require.NoError(t, err)

	require.ErrorContains(t, svc.MayStartNew(t.Context(), task), "read the settings of the orchestrator")
}
