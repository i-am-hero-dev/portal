package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

func TestTaskStopOffline(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant"}
	r := &model.Run{ID: bson.NewObjectID(), RunnerID: &rn.ID, TenantID: rn.TenantID, LeaseEpoch: 4, KeeperSession: true, State: model.RunOffline, TaskStop: true}
	store := mocks.NewRunStorage(t)
	store.EXPECT().Get(mock.Anything, "tenant", r.ID).Return(r, nil)
	released := false
	store.EXPECT().SetIfOffline(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run, set bson.D) (bool, error) {
		released = r.LeaseEpoch == 4 && r.State == model.RunOffline && set[0].Value == model.RunCancelled
		return released, nil
	})
	runs, err := NewRuns(RunConfig{Runs: store, Tasks: svcmocks.NewTasks(t), Available: svcmocks.NewAvailability(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	for _, epoch := range []int64{2, 3} {
		_, err = runs.Report(proto.WithLeaseEpoch(t.Context(), epoch), rn, r.ID.Hex(), &runner.Report{KeeperSession: true, State: model.RunPreparing})
		require.ErrorIs(t, err, runner.ErrStaleEpoch)
		require.Equal(t, epoch == 3, released)
	}
}
