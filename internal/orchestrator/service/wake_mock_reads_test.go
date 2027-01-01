package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
)

// toldSince captures from when the last Events.Told was asked; it still reads earlier.
func (s *ticker) toldSince() *time.Time {
	a, since := mock.Anything, new(time.Time)
	events := s.cfg.Events.(*mocks.Events)
	events.EXPECT().Told(a, a, a).Unset()
	events.EXPECT().Told(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, from time.Time) ([]model.Run, error) {
		*since = from
		return s.earlier, nil
	}).Maybe()
	return since
}

// checkedKnown captures how many known things the checks of Store.SetChecked wrote.
func (s *ticker) checkedKnown() *[]int {
	a, known := mock.Anything, new([]int)
	store := s.cfg.Store.(*mocks.Store)
	store.EXPECT().SetChecked(a, a, a, a).Unset()
	store.EXPECT().SetChecked(a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, at time.Time, n int) error {
		s.wrote.checked, *known = append(s.wrote.checked, at), append(*known, n)
		return nil
	}).Maybe()
	return known
}

// ownBatches states what the next calls of Store.OwnRuns read, one batch each: each call
// has to ask for the runs before the oldest one of the batch before it.
func (s *ticker) ownBatches(batches ...[]model.Run) {
	a := mock.Anything
	store := s.cfg.Store.(*mocks.Store)
	store.EXPECT().OwnRuns(a, a, a, a, a).Unset()
	var before any = a
	for _, batch := range batches {
		store.EXPECT().OwnRuns(a, s.project, s.set.OnAt, before, 50).Return(batch, nil).Once()
		before = batch[len(batch)-1].At
	}
}
