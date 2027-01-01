package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
)

// The status of a commit has the steps kept for it, with what failed in them.
func TestStatus_HasTheStoredFailuresOfACommit(t *testing.T) {
	lines, steps, deliveries := releasemocks.NewLines(t), releasemocks.NewSteps(t), servicemocks.NewDeliveries(t)
	svc, err := service.New(&service.Config{
		Lines: lines, All: releasemocks.NewAllLines(t), Marks: releasemocks.NewMarks(t), Steps: steps, Deliveries: deliveries,
		Tasks: servicemocks.NewTasks(t), Verdicts: servicemocks.NewVerdicts(t), Uses: servicemocks.NewRepoUses(t),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return nil, nil }, Logger: zap.NewNop(),
	}, "")
	require.NoError(t, err)
	project, sha := bson.NewObjectID(), "0123456789abcdef0123456789abcdef01234567"
	stored := []model.Step{{SHA: sha, Name: "main-tests", Failed: true, More: 2, Failures: []model.Failure{{Test: "TestCart", Error: "got 1"}}}}
	lines.EXPECT().Get(mock.Anything, project).Return(&model.Line{ProjectID: project, Repo: "acme/app", Production: sha}, nil).Once()
	deliveries.EXPECT().WithCommits(mock.Anything, []string{sha}).Return(nil, nil).Once()
	deliveries.EXPECT().DeployedAs(mock.Anything, project, mock.Anything, sha).Return(nil, nil).Once()
	steps.EXPECT().Of(mock.Anything, project, sha).Return(stored, nil).Once()

	got, err := svc.Status(context.Background(), project, "")
	require.NoError(t, err)
	assert.Equal(t, stored, got.Steps)
}
