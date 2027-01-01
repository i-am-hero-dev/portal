package temporal_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan/holds"
	holdmocks "iamhero.dev/internal/secscan/holds/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/tasks"
	"iamhero.dev/internal/secscan/tasks/mocks"
	scantemporal "iamhero.dev/internal/secscan/temporal"
)

// The step of the holds also tells their outcomes, so the sweep needs no new step.
func TestHoldFindings_TellsTheOutcomes(t *testing.T) {
	store := mocks.NewTellStore(t)
	store.EXPECT().ToTell(mock.Anything, tasks.Batch).Return(nil, nil).Once()
	a := &scantemporal.Activities{Teller: &tasks.Teller{Store: store}}

	require.NoError(t, a.HoldFindings(context.Background()))
}

// A hold step that fails stops no telling, and a finding that is not told fails the step.
func TestHoldFindings_AFailureOfOneStopsNotTheOther(t *testing.T) {
	queue := holdmocks.NewStore(t)
	queue.EXPECT().HoldQueue(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("holds away"))
	store := mocks.NewTellStore(t)
	fd := model.Finding{ID: bson.NewObjectID(), TenantID: "alice", TaskKey: "DEMO-1"}
	store.EXPECT().ToTell(mock.Anything, tasks.Batch).Return([]model.Finding{fd}, nil)
	store.EXPECT().TellTried(mock.Anything, fd.ID, mock.Anything).Return(nil).Once()
	a := &scantemporal.Activities{Holds: &holds.Sweeper{Store: queue}, Teller: &tasks.Teller{Store: store, Log: zap.NewNop(),
		Alive: func(context.Context, bson.ObjectID) error { return errors.New("projects away") }}}

	err := a.HoldFindings(context.Background())

	require.ErrorContains(t, err, "holds away")
	require.ErrorContains(t, err, "outcome not told: 1")
}
