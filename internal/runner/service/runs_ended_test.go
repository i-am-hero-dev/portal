package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

func TestEndedRuns_OnlyTheRunnersEndedRuns(t *testing.T) {
	ctx, store := t.Context(), mocks.NewRunStorage(t)
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "team"}
	other := bson.NewObjectID()
	var ask, want []string
	add := func(state string, owner *bson.ObjectID, over bool) {
		r := &model.Run{ID: bson.NewObjectID(), State: state, RunnerID: owner}
		store.EXPECT().Get(ctx, "team", r.ID).Return(r, nil).Once()
		ask = append(ask, r.ID.Hex())
		if over {
			want = append(want, r.ID.Hex())
		}
	}
	for _, state := range []string{model.RunCleaned, model.RunFailed, model.RunCancelled} {
		add(state, &rn.ID, true)
	}
	for _, state := range model.LiveStates {
		add(state, &rn.ID, false)
	}
	add(model.RunFailed, &other, false)
	add(model.RunCancelled, nil, false)
	unknown := bson.NewObjectID()
	store.EXPECT().Get(ctx, "team", unknown).Return(nil, runner.ErrRunNotFound).Once()
	ask = append(ask, unknown.Hex(), "not-a-run")

	runs, err := service.NewRuns(service.RunConfig{Runs: store, Tasks: struct{ service.Tasks }{}, Available: struct{ service.Availability }{}, Workflows: mocks.NewWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	got, err := runs.EndedRuns(ctx, rn, ask)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	store.EXPECT().Get(ctx, "team", unknown).Return(nil, assert.AnError).Once()
	_, err = runs.EndedRuns(ctx, rn, []string{unknown.Hex()})
	require.ErrorIs(t, err, assert.AnError)
}
