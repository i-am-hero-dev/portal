package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	temporalmocks "go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditmocks "iamhero.dev/internal/audit/mocks"
	"iamhero.dev/internal/event"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	scanmodel "iamhero.dev/internal/secscan/model"
	scantasks "iamhero.dev/internal/secscan/tasks"
	scanmocks "iamhero.dev/internal/secscan/tasks/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tierpredict"
	predictmocks "iamhero.dev/internal/tierpredict/mocks"
	"iamhero.dev/pkg/utc"
)

// The usual prediction starts with the task of a finding. Where the scan knows the tier it
// seeds it over that run (TestApplySeed_OnceAndKept); elsewhere the usual one stands.
func TestScanTasks_TheUsualPrediction(t *testing.T) {
	for name, c := range map[string]struct{ repo, security bool }{
		"no tier security":  {repo: true},
		"tier security":     {repo: true, security: true},
		"no confirmed repo": {},
	} {
		t.Run(name, func(t *testing.T) {
			pid, now, log := bson.NewObjectID(), utc.Now(), zap.NewNop()
			finding := scanmodel.Finding{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: pid, Repo: "acme/shop", SHA: "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", Rule: "exec", Path: "cmd/run.go", Line: 12, PathID: "p", FoundAt: now}

			tasks, find := taskmocks.NewStorage(t), scanmocks.NewFinder(t)
			find.EXPECT().FindBySecFinding(mock.Anything, pid, finding.ID).Return(nil, task.ErrTaskNotFound).Once()
			tasks.EXPECT().NextNumber(mock.Anything, pid).Return(1, nil).Once()
			var made *taskmodel.Task
			tasks.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, in *taskmodel.Task) {
				in.ID, made = bson.NewObjectID(), in
			}).Return(nil).Once()
			projects := projectmocks.NewStorage(t)
			projects.EXPECT().FindByID(mock.Anything, pid).Return(&projectmodel.Project{ID: pid, TenantID: "alice", Name: "Demo", Key: "DEMO", CreatedAt: now, UpdatedAt: now}, nil)
			audits := auditmocks.NewService(t)
			audits.EXPECT().Insert(mock.Anything, mock.Anything).Maybe()

			usual, runs, tc := predictmocks.NewTiers(t), predictmocks.NewStore(t), temporalmocks.NewClient(t)
			usual.EXPECT().Applies(mock.Anything, mock.Anything).Return(c.repo, nil).Once()
			if c.repo {
				usual.EXPECT().MarkCreationStarted(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()
				runs.EXPECT().Start(mock.Anything, mock.Anything).Return(nil).Once()
				tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.MatchedBy(func(in tierpredict.Input) bool { return in.TaskID == made.ID.Hex() })).Return(nil, nil).Once()
			}
			scan := scanmocks.NewTiers(t)
			scan.EXPECT().CanPredict(mock.Anything, mock.Anything, scantasks.Tier).Return(c.security, nil).Once()
			if c.security {
				scan.EXPECT().RecordSeed(mock.Anything, mock.Anything, scantasks.Tier).Return(true, nil).Once()
			}
			found := scanmocks.NewStore(t)
			found.EXPECT().Waiting(mock.Anything, mock.Anything).Return([]scanmodel.Finding{finding}, nil).Once()
			found.EXPECT().Linked(mock.Anything, finding.ID, "DEMO-1").Return(nil).Once()

			llm := config.LLMConfig{TierPredict: true, AnthropicKey: "k"}
			predict := usualPrediction(llm, func() task.CreateHook { return tierpredict.NewStarter(tc, "q", usual, runs, log) })
			filer, err := scanFiler(tasks, find, projects, audits, predict, nil, scan, event.NewNoopPublisher(log), log)
			require.NoError(t, err)
			filer.Store = found
			filed, failed, err := filer.FileWaiting(t.Context())
			require.NoError(t, err)
			require.Equal(t, []int{1, 0}, []int{filed, failed})
		})
	}
}

// Without the switch or without a key of a model nothing predicts.
func TestUsualPrediction_OffWithoutAModel(t *testing.T) {
	for _, llm := range []config.LLMConfig{{AnthropicKey: "k"}, {TierPredict: true}} {
		assert.Nil(t, usualPrediction(llm, func() task.CreateHook { t.Error("it was started"); return nil }))
	}
}
