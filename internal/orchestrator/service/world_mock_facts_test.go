package service_test

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func (w *world) runFacts(facts *mocks.RunFacts) {
	a := mock.Anything
	facts.EXPECT().Day(a, a, a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, []model.Run, []*runnermodel.Run, time.Time, time.Time) (*model.Day, error) {
		out := w.day
		return &out, nil
	}).Maybe()
	facts.EXPECT().Reviews(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]*runnermodel.Run, error) { return w.hosted, nil }).Maybe()
	facts.EXPECT().ReviewsAll(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (bool, error) { return w.reviews, nil }).Maybe()
	facts.EXPECT().ReviewPaidBy(a, a).Return(w.project, true, nil).Maybe()
	facts.EXPECT().NoResult(a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, bson.ObjectID, int) (int, error) { return w.noResult, nil }).Maybe()
	facts.EXPECT().Slots(a, a).RunAndReturn(func(context.Context, string) ([]string, error) { return w.slots, nil }).Maybe()
	facts.EXPECT().Results(a, a).RunAndReturn(func(context.Context, []bson.ObjectID) (map[bson.ObjectID]orchestrator.Result, error) {
		return w.results, nil
	}).Maybe()
	facts.EXPECT().Live(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (*orchestrator.LiveRun, error) {
		if w.live == nil {
			return nil, orchestrator.ErrNoRun
		}
		out := *w.live
		return &out, nil
	}).Maybe()
}

// happened is a project where only what a test puts into events happened.
func (w *world) happened(events *mocks.Events) {
	a := mock.Anything
	events.EXPECT().Between(a, a).RunAndReturn(func(_ context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
		w.betweenFor = q
		return slices.Clone(w.events), nil
	}).Maybe()
	events.EXPECT().Handled(a, a).RunAndReturn(func(context.Context, []bson.ObjectID) ([]bson.ObjectID, error) { return w.handled, nil }).Maybe()
	events.EXPECT().NextDue(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, after time.Time) (time.Time, error) {
		w.dueAfter = after
		return w.due, nil
	}).Maybe()
	events.EXPECT().Stuck(a, a).RunAndReturn(func(_ context.Context, q *orchestrator.StuckQuery) ([]model.Event, error) {
		w.stuckFor = q
		return slices.Clone(w.stuck), nil
	}).Maybe()
	events.EXPECT().Told(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]model.Run, error) {
		return w.earlier, nil
	}).Maybe()
	events.EXPECT().Free(a, a, a).RunAndReturn(func(context.Context, []string, time.Time) ([]string, error) { return w.free, nil }).Maybe()
	events.EXPECT().Backs(a, a, a, a).Return(nil, nil).Maybe()
	events.EXPECT().Moves(a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, []string, time.Time) (*orchestrator.Moves, error) {
		out := w.moves
		return &out, nil
	}).Maybe()
	events.EXPECT().Nobody(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]orchestrator.Unassigned, error) {
		return w.nobody, nil
	}).Maybe()
	events.EXPECT().OpenPulls(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (int, error) { return w.pulls, w.pullsErr }).Maybe()
}

func (w *world) others(tasks *svcmocks.Tasks, sessions *svcmocks.Sessions, notify *svcmocks.Notifier) {
	a := mock.Anything
	tasks.EXPECT().GetByKey(a, a).RunAndReturn(func(_ context.Context, key string) (*taskmodel.Task, error) {
		for name, t := range w.tasks { // the service looks a task up by its id as well
			if strings.EqualFold(name, key) || strings.EqualFold(t.ID.Hex(), key) {
				out := *t
				return &out, nil
			}
		}
		return nil, errx.NotFound("task not found")
	}).Maybe()
	w.sessions = sessions
	sessions.EXPECT().OpenSessions(a, a).RunAndReturn(func(context.Context, bson.ObjectID) ([]orchestrator.Session, error) {
		if w.onSessionsRead != nil {
			w.onSessionsRead()
		}
		return w.open, nil
	}).Maybe()
	sessions.EXPECT().Session(a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, id string) (*orchestrator.Session, error) {
		if i := slices.IndexFunc(w.open, func(o orchestrator.Session) bool { return o.ID == id }); i >= 0 {
			return &w.open[i], nil
		}
		if slices.Contains(w.unknown, id) {
			return nil, nil
		}
		return &orchestrator.Session{ID: id}, nil
	}).Maybe()
	notify.EXPECT().Budget(a, a, a).RunAndReturn(func(_ context.Context, _ *model.Settings, n *orchestrator.BudgetNotice) error {
		if w.sendErr != nil {
			return w.sendErr
		}
		w.notices = append(w.notices, n)
		return nil
	}).Maybe()
}
