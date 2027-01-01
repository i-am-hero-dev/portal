//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	orchmocks "iamhero.dev/internal/orchestrator/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	orchsvcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/utc"
)

// orchestrator is the real service. It decides whether a run starts and what it is told;
// what it reads is the scene. The runs that it starts come to f.starts.
func (f *fixture) orchestrator(t *testing.T, tasks task.Service) {
	t.Helper()
	sessions, own := orchsvcmocks.NewSessions(t), orchsvcmocks.NewOwnRuns(t)
	sessions.EXPECT().OpenSessions(a, a).Return(f.open, nil).Maybe()
	own.EXPECT().Ready(a, a).Return(nil).Maybe()
	own.EXPECT().Watch(a, a).Return(false, nil).Maybe()
	own.EXPECT().StartOrchestrator(a, a).RunAndReturn(func(_ context.Context, in *runner.OrchestratorStart) error {
		f.starts = append(f.starts, in)
		return nil
	}).Maybe()
	var err error
	f.svc, err = orchsvc.New(&orchsvc.Config{
		Store: f.settingsStore(t), Facts: f.runFacts(t), Events: f.happened(t), Asks: f.asks(t), Tasks: tasks, Sessions: sessions, Own: own,
		Hosted: func(context.Context) (bool, error) { return f.hosted, nil },
		Now:    func() time.Time { return utc.Now().Add(f.skip) },
		Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	f.srv.WithOrchestrators(f.svc)
}

// settingsStore has the settings of the owner and no run from before.
func (s *scene) settingsStore(t *testing.T) *orchmocks.Store {
	m := orchmocks.NewStore(t)
	e := m.EXPECT()
	e.Get(a, a).RunAndReturn(func(context.Context, bson.ObjectID) (*orchmodel.Settings, error) {
		out := s.set
		return &out, nil
	}).Maybe()
	e.LastRun(a, a, a).Return(nil, nil).Maybe()
	e.LastState(a, a, a).Return(nil, nil).Maybe()
	e.Runs(a, a, a, a).Return(nil, nil).Maybe()
	e.OwnRuns(a, a, a, a, a).Return(nil, nil).Maybe()
	e.AddRun(a, a).Return(nil).Maybe()
	e.SetNotStarted(a, a, a).Return(nil).Maybe()
	e.SetChecked(a, a, a, a).Return(nil).Maybe()
	e.CloseDay(a, a, a).Return(nil).Maybe()
	otherwise[orchestrator.Store](&m.Mock)
	return m
}

// runFacts: no run is live and nothing was spent.
func (s *scene) runFacts(t *testing.T) *orchmocks.RunFacts {
	m := orchmocks.NewRunFacts(t)
	e := m.EXPECT()
	e.Day(a, a, a, a, a, a).Return(&orchmodel.Day{}, nil).Maybe()
	e.Reviews(a, a, a).Return(nil, nil).Maybe()
	e.ReviewsAll(a, a).Return(false, nil).Maybe()
	e.NoResult(a, a, a, a).Return(0, nil).Maybe()
	e.Results(a, a).Return(nil, nil).Maybe()
	e.AtWork(a, a, a, a).RunAndReturn(func(_ context.Context, ids []string, _ []bson.ObjectID, _ time.Time) (map[string]bool, error) {
		out := map[string]bool{}
		for _, id := range ids {
			out[id] = slices.ContainsFunc(s.tasks, func(k *seeded) bool {
				c := k.now().Claim
				return c != nil && c.Waits == nil && c.ActorID == actorOf(id)
			})
		}
		return out, nil
	}).Maybe()
	otherwise[orchestrator.RunFacts](&m.Mock)
	return m
}

func (s *scene) happened(t *testing.T) *orchmocks.Events {
	m := orchmocks.NewEvents(t)
	e := m.EXPECT()
	e.Between(a, a).RunAndReturn(func(context.Context, *orchestrator.EventQuery) ([]orchmodel.Event, error) {
		return slices.Clone(s.events), nil
	}).Maybe()
	e.NextDue(a, a, a).Return(time.Time{}, nil).Maybe()
	e.Stuck(a, a).Return(nil, nil).Maybe()
	e.Told(a, a, a).Return(nil, nil).Maybe()
	e.Handled(a, a).Return(nil, nil).Maybe()
	e.Moves(a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, []string, time.Time) (*orchestrator.Moves, error) {
		return &orchestrator.Moves{Free: slices.Clone(s.free)}, nil
	}).Maybe()
	e.Nobody(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]orchestrator.Unassigned, error) {
		return slices.Clone(s.nobody), nil
	}).Maybe()
	e.Free(a, a, a).RunAndReturn(func(_ context.Context, of []string, _ time.Time) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(s.free), func(id string) bool { return !slices.Contains(of, id) }), nil
	}).Maybe()
	e.Backs(a, a, a, a).Return(nil, nil).Maybe()
	e.UnheldBacks(a, a, a).Return(nil, nil).Maybe()
	e.SentBack(a, a).Return(false, nil).Maybe()
	e.Seen(a, a, a, a).Return(false, nil).Maybe() // no session has read anything meanwhile
	e.Declined(a, a, a, a).Return(nil, time.Time{}, nil).Maybe()
	otherwise[orchestrator.Events](&m.Mock)
	return m
}

// asks: a request for work is stored and is an event from then on.
func (s *scene) asks(t *testing.T) *orchmocks.Asks {
	m := orchmocks.NewAsks(t)
	e := m.EXPECT()
	e.Using(a, a).RunAndReturn(func(context.Context, string) ([]orchmodel.Settings, error) { return []orchmodel.Settings{s.set}, nil }).Maybe()
	e.Last(a, a).Return(nil, nil).Maybe()
	e.Put(a, a, a).RunAndReturn(func(_ context.Context, _, ask *orchmodel.Ask) (*orchmodel.Ask, error) {
		s.events = append(s.events, orchmodel.Event{Kind: orchmodel.EventAsks, At: ask.At, SessionID: ask.SessionID, Slots: ask.Slots})
		return ask, nil
	}).Maybe()
	otherwise[orchestrator.Asks](&m.Mock)
	return m
}
