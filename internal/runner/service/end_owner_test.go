package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	servicemocks "iamhero.dev/internal/runner/service/mocks"
)

// The live runs of a person who left end, their workflows hear it, and a run that stays live is an
// error to try again.
func TestEndOwner(t *testing.T) {
	ctx := context.Background()
	store, flows, live := mocks.NewRunStorage(t), mocks.NewWorkflows(t), servicemocks.NewLiveRuns(t)
	run := &model.Run{ID: bson.NewObjectID(), TenantID: "team", State: model.RunQueued}
	store.EXPECT().SetIfLive(ctx, "team", run.ID, mock.MatchedBy(func(set bson.D) bool {
		return len(set) == 3 && set[0] == bson.E{Key: "state", Value: model.RunFailed} && set[1] == bson.E{Key: "reason", Value: service.OwnerLeft} && set[2].Key == "updatedAt"
	})).Return(true, nil).Once()
	flows.EXPECT().Signal(ctx, run).Return(nil).Once()
	live.EXPECT().LiveOfOwner(ctx).Return([]*model.Run{run}, nil).Once()
	live.EXPECT().LiveOfOwner(ctx).Return(nil, nil).Once()
	runs, err := service.NewRuns(service.RunConfig{Runs: store, Tasks: struct{ service.Tasks }{}, Available: struct{ service.Availability }{}, Workflows: flows, Log: zap.NewNop()})
	require.NoError(t, err)
	n, err := runs.EndOwner(ctx, live)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, model.RunFailed, run.State)
	assert.Equal(t, service.OwnerLeft, run.Reason)

	store.EXPECT().SetIfLive(ctx, "team", run.ID, mock.Anything).Return(false, assert.AnError).Once()
	live.EXPECT().LiveOfOwner(ctx).Return([]*model.Run{run}, nil).Twice()
	_, err = runs.EndOwner(ctx, live)
	assert.ErrorIs(t, err, runner.ErrStillLive)
}
