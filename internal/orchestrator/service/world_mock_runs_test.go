package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
)

// runReads are what the reads of recorded runs answer.
type runReads struct {
	runs      []model.Run // Runs
	last      *model.Run  // LastRun
	lastState *model.Run  // LastState
	own       []model.Run // OwnRuns
}

func (w *world) runStore(store *mocks.Store) {
	a := mock.Anything
	store.EXPECT().AddRun(a, a).RunAndReturn(func(_ context.Context, r *model.Run) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.wrote.added = append(w.wrote.added, *r)
		return nil
	}).Maybe()
	store.EXPECT().DropRun(a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.wrote.dropped = append(w.wrote.dropped, id)
		return nil
	}).Maybe()
	store.EXPECT().SetReplaced(a, a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID, why string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.replaceErr == nil {
			w.wrote.replaced = append(w.wrote.replaced, id.Hex()+" "+why)
		}
		return w.replaceErr
	}).Maybe()
	store.EXPECT().Runs(a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, since, ticks time.Time) ([]model.Run, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.runsSince, w.runsTicks = since, ticks
		return w.read.runs, nil
	}).Maybe()
	store.EXPECT().LastRun(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, model.Role) (*model.Run, error) {
		return w.read.last, nil
	}).Maybe()
	store.EXPECT().OwnRuns(a, a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time, time.Time, int) ([]model.Run, error) {
		return w.read.own, nil
	}).Maybe()
	store.EXPECT().LastState(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, since time.Time) (*model.Run, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.stateSince = since
		return w.read.lastState, nil
	}).Maybe()
	store.EXPECT().TickCost(a, a).Return(0, nil).Maybe()
	store.EXPECT().EndTick(a, a).Return(true, nil).Maybe()
	store.EXPECT().ProjectOf(a, a).Return(w.project, true, nil).Maybe()
	store.EXPECT().EndRun(a, a, a).Return(w.project, true, nil).Maybe()
	store.EXPECT().OpenLogs(a, a).Return(nil, nil).Maybe()
}
