package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
)

// writes are the arguments of the storage writes, in order. No read answers from them.
type writes struct {
	saves      []saved
	pauses     []pause
	told       []model.Notice
	closed     []string
	notStarted []string
	checked    []time.Time
	added      []model.Run
	dropped    []bson.ObjectID
	replaced   []string // why, per call of SetReplaced
}

type pause struct {
	paused bool
	change *model.Change
}

type saved struct {
	set model.Settings
	how orchestrator.Saving
}

func (w *world) settingsStore(store *mocks.Store) {
	a := mock.Anything
	store.EXPECT().Get(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Settings, error) {
		if w.onStateRead != nil {
			w.onStateRead()
		}
		out := w.set // the service changes what it gets
		return &out, nil
	}).Maybe()
	store.EXPECT().Save(a, a, a).RunAndReturn(func(_ context.Context, s *model.Settings, how *orchestrator.Saving) error {
		w.wrote.saves = append(w.wrote.saves, saved{set: *s, how: *how})
		return w.saveErr
	}).Maybe()
	store.EXPECT().SetPaused(a, a, a, a).RunAndReturn(func(_ context.Context, _ *model.Settings, paused bool, change *model.Change) error {
		w.wrote.pauses = append(w.wrote.pauses, pause{paused: paused, change: change})
		if len(w.pauseErrs) == 0 {
			return nil
		}
		err := w.pauseErrs[0]
		w.pauseErrs = w.pauseErrs[1:]
		return err
	}).Maybe()
	store.EXPECT().MarkTold(a, a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, n model.Notice, _ string, _ time.Time) error {
		w.wrote.told = append(w.wrote.told, n)
		return nil
	}).Maybe()
	store.EXPECT().CloseDay(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, day string) error {
		w.wrote.closed = append(w.wrote.closed, day)
		return nil
	}).Maybe()
	store.EXPECT().SetNotStarted(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, why string) error {
		w.wrote.notStarted = append(w.wrote.notStarted, why)
		return nil
	}).Maybe()
	store.EXPECT().SetChecked(a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, at time.Time, _ int) error {
		w.wrote.checked = append(w.wrote.checked, at)
		return nil
	}).Maybe()
}
