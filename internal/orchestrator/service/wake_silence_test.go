package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	orchmocks "iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// turnWorld is a project whose orchestrator is in the middle of a turn, on mocks.
type turnWorld struct {
	svc    *service.Service
	own    *mocks.OwnRuns
	set    *model.Settings
	runs   []model.Run // the newest first
	live   map[bson.ObjectID]bool
	events []model.Event
	now    time.Time
	cfg    *service.Config // what svc was made of
	tasks  *mocks.Tasks
	stored *orchmocks.Events
}

func newTurnWorld(t *testing.T) *turnWorld {
	t.Helper()
	noon := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	project, first := bson.NewObjectID(), bson.NewObjectID()
	w := &turnWorld{own: mocks.NewOwnRuns(t), now: noon, live: map[bson.ObjectID]bool{first: true}}
	w.set = &model.Settings{ProjectID: project, On: true, Goal: "DEMO-1", OwnerID: "alice", DailyUSD: 100, Executors: 1, Heartbeat: 480, OnAt: noon.Add(-time.Hour), UpdatedAt: noon.Add(-time.Hour)}
	w.runs = []model.Run{{ProjectID: project, RunID: first, Role: model.RoleOrchestrator, At: noon.Add(-time.Minute), Through: noon.Add(-time.Minute), Log: model.NewLog(nil)}}
	store, facts, events, tasks := orchmocks.NewStore(t), orchmocks.NewRunFacts(t), orchmocks.NewEvents(t), mocks.NewTasks(t)

	store.EXPECT().Get(mock.Anything, project).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Settings, error) { s := *w.set; return &s, nil })
	newest := func() *model.Run { r := w.runs[0]; return &r }
	store.EXPECT().LastRun(mock.Anything, project, model.RoleOrchestrator).RunAndReturn(func(context.Context, bson.ObjectID, model.Role) (*model.Run, error) { return newest(), nil }).Maybe()
	store.EXPECT().Runs(mock.Anything, project, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID, time.Time, time.Time) ([]model.Run, error) { return w.runs, nil }).Maybe()
	store.EXPECT().OwnRuns(mock.Anything, project, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, _, before time.Time, _ int) ([]model.Run, error) {
		if before.Before(w.now) {
			return nil, nil
		}
		return w.runs, nil
	}).Maybe()
	store.EXPECT().LastState(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().CloseDay(mock.Anything, project, mock.Anything).Return(nil).Maybe()
	store.EXPECT().DropRun(mock.Anything, mock.Anything).Return(nil).Maybe() // a start that was refused
	store.EXPECT().AddRun(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		w.runs = append([]model.Run{*r}, w.runs...)
		return nil
	}).Maybe()

	facts.EXPECT().ReviewsAll(mock.Anything, project).Return(false, nil).Maybe()
	facts.EXPECT().Reviews(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	facts.EXPECT().Results(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	facts.EXPECT().Day(mock.Anything, project, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID, []model.Run, []*runnermodel.Run, time.Time, time.Time) (*model.Day, error) {
		day := &model.Day{}
		for id := range w.live {
			day.Live = append(day.Live, id)
		}
		return day, nil
	}).Maybe()
	facts.EXPECT().Live(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*orchestrator.LiveRun, error) {
		return &orchestrator.LiveRun{OwnerID: "alice", Tick: &runnermodel.Tick{ID: id}}, nil
	}).Maybe()

	// Nothing the first run was told of was handled: its turn did not end well.
	events.EXPECT().Handled(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Between(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *orchestrator.EventQuery) (out []model.Event, err error) {
		for i := range w.events {
			if e := &w.events[i]; !e.At.Before(q.Since) && e.At.Before(q.Until) {
				out = append(out, *e)
			}
		}
		return out, nil
	}).Maybe()
	events.EXPECT().Stuck(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Told(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Moves(mock.Anything, project, mock.Anything, mock.Anything).Return(&orchestrator.Moves{}, nil).Maybe()
	events.EXPECT().Nobody(mock.Anything, project, mock.Anything).Return(nil, nil).Maybe()
	tasks.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(&taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: project, Status: taskmodel.StatusInProgress}, nil).Maybe()

	var err error
	w.tasks, w.stored = tasks, events
	w.cfg = &service.Config{Store: store, Facts: facts, Events: events, Tasks: tasks, Sessions: mocks.NewSessions(t), Own: w.own, Now: func() time.Time { return w.now }, Logger: zap.NewNop()}
	w.svc, err = service.New(w.cfg)
	require.NoError(t, err)
	return w
}

func (w *turnWorld) wake(t *testing.T) service.Next {
	t.Helper()
	next, err := w.svc.Wake(tenant.Set(t.Context(), "alice"), w.set.ProjectID, nil)
	require.NoError(t, err)
	return next
}

// The workflow of the wake adds 10 seconds before each look. The heartbeat is 8 hours.
func TestWake_LooksAtAnOpenTurnEachMinute(t *testing.T) {
	for name, change := range map[string]func(s *model.Settings){
		"on": func(*model.Settings) {}, "paused": func(s *model.Settings) { s.Paused = true }, "off": func(s *model.Settings) { s.On = false },
	} {
		t.Run(name, func(t *testing.T) {
			w := newTurnWorld(t)
			change(w.set)
			w.own.EXPECT().Watch(mock.Anything, w.runs[0].RunID).Return(false, nil).Times(3)
			for range 3 { // the first look and those after it
				next := w.wake(t)
				require.False(t, next.Over)
				assert.LessOrEqual(t, next.At.Sub(w.now)+10*time.Second, time.Minute)
				w.now = next.At
			}
		})
	}
}

// An event comes while the turn is silent, another after its end: one run is told of both
// and of what the silent one was started for.
func TestWake_AnEventDuringTheSilence(t *testing.T) {
	w := newTurnWorld(t)
	silent := w.runs[0].RunID
	verdict := func(key string, at time.Time) {
		w.events = append(w.events, model.Event{Kind: model.EventVerdict, TaskKey: key, Detail: "ok", At: at})
	}
	verdict("DEMO-2", w.now.Add(-2*time.Minute)) // what it was started for
	w.now = w.now.Add(8 * time.Minute)
	verdict("DEMO-3", w.now)
	w.own.EXPECT().Watch(mock.Anything, silent).Return(false, nil).Once()
	w.wake(t)
	require.Len(t, w.runs, 1, "one session at a time")

	w.now = w.now.Add(8 * time.Minute)
	w.own.EXPECT().Watch(mock.Anything, silent).RunAndReturn(func(context.Context, bson.ObjectID) (bool, error) {
		delete(w.live, silent)
		return true, nil
	}).Once()
	assert.Equal(t, w.now, w.wake(t).At, "it looks again at once")
	verdict("DEMO-4", w.now)

	w.now = w.now.Add(10 * time.Second)
	var started []*runner.OrchestratorStart
	w.own.EXPECT().Ready(mock.Anything, w.set.ProjectID).Return(nil)
	w.own.EXPECT().StartOrchestrator(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.OrchestratorStart) error {
		started = append(started, in)
		w.live[in.ID] = true
		return nil
	})
	next := w.wake(t)
	require.Len(t, started, 1)
	assert.Equal(t, w.now.Add(45*time.Second), next.At, "the new turn is watched, whatever the heartbeat")
	for _, key := range []string{"DEMO-2", "DEMO-3", "DEMO-4"} {
		assert.Contains(t, started[0].Prompt, key)
	}
	w.own.EXPECT().Watch(mock.Anything, started[0].ID).Return(false, nil)
	w.wake(t)
	assert.Len(t, started, 1, "the end of the silent run wakes the project too")
}

// Another start won between the look and this one: its turn is watched as soon.
func TestWake_AStartThatAnotherWonLooksSoon(t *testing.T) {
	w := newTurnWorld(t)
	delete(w.live, w.runs[0].RunID)
	w.events = append(w.events, model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-2", Detail: "ok", At: w.now.Add(-2 * time.Minute)})
	w.own.EXPECT().Ready(mock.Anything, w.set.ProjectID).Return(nil)
	w.own.EXPECT().StartOrchestrator(mock.Anything, mock.Anything).Return(runner.ErrRunLive).Once()
	assert.Equal(t, w.now.Add(45*time.Second), w.wake(t).At)
}
