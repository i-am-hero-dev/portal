package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
)

// coreEvent is an event of a task.
func coreEvent(kind model.EventKind, key string) model.Event {
	return model.Event{Kind: kind, TaskKey: key}
}

func coreReview(key string) model.Event { return coreEvent(model.EventReview, key) }

// coreMachine makes the look ask the real runner domain whether the project's machine can
// take a run.
func coreMachine(s *ticker) *runnermodel.Runner {
	o := newOrch(s.world.t)
	own := s.cfg.Own.(*svcmocks.OwnRuns)
	own.EXPECT().Ready(mock.Anything, mock.Anything).Unset()
	ready := o.own()
	own.EXPECT().Ready(mock.Anything, mock.Anything).RunAndReturn(ready.Ready).Maybe()
	return o.machines[0]
}

// coreNotAReview makes the facts know no review that a project pays for.
func coreNotAReview(s *ticker) {
	facts := s.cfg.Facts.(*mocks.RunFacts)
	facts.EXPECT().ReviewPaidBy(mock.Anything, mock.Anything).Unset()
	facts.EXPECT().ReviewPaidBy(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (bson.ObjectID, bool, error) {
		return bson.ObjectID{}, false, nil
	}).Maybe()
}

// coreEnds captures the runs that Store.EndRun was given.
func coreEnds(s *ticker) *[]bson.ObjectID {
	a, ended := mock.Anything, new([]bson.ObjectID)
	store := s.cfg.Store.(*mocks.Store)
	store.EXPECT().EndRun(a, a, a).Unset()
	store.EXPECT().EndRun(a, a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID, _ time.Time) (bson.ObjectID, bool, error) {
		*ended = append(*ended, id)
		return s.project, true, nil
	}).Maybe()
	return ended
}

// coreStranger states that Store.ProjectOf reads no project for this run.
func coreStranger(s *ticker, id bson.ObjectID) {
	a := mock.Anything
	store := s.cfg.Store.(*mocks.Store)
	store.EXPECT().ProjectOf(a, a).Unset()
	store.EXPECT().ProjectOf(a, id).Return(bson.ObjectID{}, false, nil).Maybe()
	store.EXPECT().ProjectOf(a, a).Return(s.project, true, nil).Maybe()
}

// coreLive states that the newest run is live.
func coreLive(s *ticker) {
	run := s.newest()
	s.read.runs = []model.Run{*run}
	s.working(run)
}

// coreGone states that no run is live.
func coreGone(s *ticker) { s.read.runs, s.live, s.day.Live = nil, nil, nil }

// coreFinished ends the live run, which finished its turn, and states that the store reads it.
func coreFinished(s *ticker) {
	run := *s.newest()
	s.sessionEnds(true)
	s.read.runs, s.read.own, s.events = nil, []model.Run{run}, nil
}

// coreResumed pauses and resumes, and states what that stores.
func coreResumed(s *ticker) {
	require.NoError(s.world.t, s.svc.SetPaused(s.ctx, s.project, true))
	s.set.Paused = true
	require.NoError(s.world.t, s.svc.SetPaused(s.ctx, s.project, false))
	require.Len(s.world.t, s.wrote.pauses, 2)
	s.set.Paused, s.set.WokenAt, s.set.WokenBy = false, s.now(), model.EventResumed
}

// told returns what woke the run that the last event started.
func coreTold(s *ticker, events ...model.Event) string {
	before := len(s.texts)
	s.happen(events...)
	s.next()
	require.Len(s.world.t, s.texts, before+1)
	return s.woke()
}
