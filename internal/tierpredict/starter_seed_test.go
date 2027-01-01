package tierpredict_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
	"iamhero.dev/internal/tierpredict/mocks"
)

// The creation hook that comes after the security scan seeded the task stores no run and
// starts nothing.
func TestStarter_OnCreateOfASeededTaskStartsNothing(t *testing.T) {
	r := newRig(t, longText)
	before, err := r.store.Latest(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	tiers := mocks.NewTiers(t)
	tiers.EXPECT().Applies(mock.Anything, mock.Anything).Return(true, nil).Once()
	tiers.EXPECT().MarkCreationStarted(mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	tc := &fakeTemporal{}
	require.NoError(t, NewStarter(tc, "q", tiers, r.store, zap.NewNop()).OnCreate(context.WithoutCancel(r.ctx), r.task))
	require.Empty(t, tc.started)
	after, err := r.store.Latest(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	require.Equal(t, before.Gen, after.Gen, "no new run")
}
