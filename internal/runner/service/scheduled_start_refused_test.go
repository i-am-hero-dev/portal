package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// lookup is what the run storage says about the run afterwards.
type lookup struct {
	run *model.Run
	err error
}

// The allowance of a run that was not stored is given back; it stays counted
// only when the run is there because of this call or nobody can tell.
func TestScheduledStart_NotCreatedGivesTheUseBack(t *testing.T) {
	lost := errors.New("connection lost")
	mine := &model.Run{State: model.RunRunning, Start: &model.RunStart{On: "studio"}}
	for name, c := range map[string]struct {
		cause   error
		found   lookup
		back    int
		machine string
	}{
		"another run is live":      {runner.ErrRunLive, lookup{err: runner.ErrRunNotFound}, 1, ""},
		"another delivery made it": {runner.ErrRunLive, lookup{run: mine}, 1, "studio"},
		"insert failed":            {lost, lookup{err: runner.ErrRunNotFound}, 1, ""},
		"stored, answer lost":      {lost, lookup{run: mine}, 0, "studio"},
		"cannot tell":              {lost, lookup{err: lost}, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			back := 0
			store := mocks.NewRunStorage(t)
			store.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).Return(c.found.run, c.found.err)
			s := &ScheduledStart{Runs: store}
			on, err := s.notCreated(context.Background(), &model.Run{ID: bson.NewObjectID()}, func(context.Context) { back++ }, c.cause)
			require.Equal(t, c.back, back)
			require.Equal(t, c.machine, on)
			if c.machine != "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, c.cause)
		})
	}
}
