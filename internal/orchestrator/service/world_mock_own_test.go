package service_test

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
)

// runners are the runner domain as the orchestrator asks it: what starts and stops
// runs. What it does with them is tested in that domain.
type runners struct {
	mu sync.Mutex

	startErr, execErr error

	started   []*runner.OrchestratorStart
	texts     []string // every message to the orchestrator, first ones and ticks
	finished  []bson.ObjectID
	finishErr error
	watched   []bson.ObjectID
	stopped   []bson.ObjectID
	taken     []string // slots that StartExecutor finds taken
	tried     []string // the slots asked for

	place     func(slot string) error                     // of an orchestrator run; nil = it is free
	lastCheck func(may func(context.Context) error) error // nil: the check is not asked
}

// runners gives the world a runner domain that takes every run.
func (w *world) runners() *runners {
	r := &runners{}
	own, exec, stop := svcmocks.NewOwnRuns(w.t), svcmocks.NewExecutorRuns(w.t), svcmocks.NewRunStopper(w.t)
	a := mock.Anything
	own.EXPECT().Ready(a, a).Return(nil).Maybe()
	own.EXPECT().StartOrchestrator(a, a).RunAndReturn(func(_ context.Context, in *runner.OrchestratorStart) error {
		if r.place != nil {
			if err := r.place(in.Slot); err != nil {
				return err
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.startErr != nil {
			return r.startErr
		}
		r.started, r.texts = append(r.started, in), append(r.texts, in.Prompt)
		return nil
	}).Maybe()
	own.EXPECT().StartTick(a, a, a, a).RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, text string) error {
		r.texts = append(r.texts, text)
		return nil
	}).Maybe()
	own.EXPECT().FinishSession(a, a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID, _ string) error {
		r.finished = append(r.finished, id)
		return r.finishErr
	}).Maybe()
	own.EXPECT().Watch(a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID) (bool, error) {
		r.watched = append(r.watched, id)
		return false, nil
	}).Maybe()
	exec.EXPECT().StartExecutor(a, a).RunAndReturn(func(_ context.Context, in *runner.ExecutorStart) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.execErr != nil {
			return r.execErr
		}
		if r.lastCheck != nil && in.May != nil {
			if err := r.lastCheck(in.May); err != nil {
				return err
			}
		}
		r.tried = append(r.tried, in.Slot)
		if slices.Contains(r.taken, in.Slot) {
			return runner.ErrSlotTaken
		}
		return nil
	}).Maybe()
	stop.EXPECT().StopOrchestrator(a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID) error {
		r.stopped = append(r.stopped, id)
		return nil
	}).Maybe()
	w.cfg.Own, w.cfg.Executors, w.cfg.Stopper = own, exec, stop
	w.build()
	return r
}

// why returns what woke the orchestrator last.
func (r *runners) why(w *world) string {
	require.NotEmpty(w.t, r.texts)
	_, why, ok := strings.Cut(r.texts[len(r.texts)-1], "What woke you: ")
	require.True(w.t, ok)
	return why
}
