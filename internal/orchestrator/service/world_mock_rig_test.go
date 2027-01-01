package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/project"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func noon() time.Time { return utc.Now().Truncate(24 * time.Hour).Add(12 * time.Hour) }

// world is a project whose stores, facts and runners are mocks. Its fields are what
// they answer; the queries and conditional writes behind them are tested in storage.
type world struct {
	unknown []string // session ids that no store knows

	sessions       *svcmocks.Sessions
	onStateRead    func() // runs inside Store.Get, nil: nothing
	onSessionsRead func() // runs inside OpenSessions, nil: nothing
	t              *testing.T
	ctx            context.Context // the owner's web session
	project        bson.ObjectID
	svc            *service.Service
	cfg            *service.Config
	clock          func() time.Time // nil: the present, moved by skip
	skip           time.Duration

	mu    sync.Mutex
	set   model.Settings // what Store.Get reads
	read  runReads
	wrote writes
	tasks map[string]*taskmodel.Task
	day   model.Day // what Facts.Day reads

	live    *orchestrator.LiveRun // what Facts.Live reads, nil: no such run
	handled []bson.ObjectID       // what Events.Handled reads
	earlier []model.Run           // what Events.Told reads
	events  []model.Event
	reviews bool // every hand-over is reviewed

	notices []*orchestrator.BudgetNotice

	open       []orchestrator.Session    // the open sessions of the project
	sendErr    error                     // why no notice can be sent
	saveErr    error                     // what Store.Save returns
	pauseErrs  []error                   // what the next calls of Store.SetPaused return, then nil
	replaceErr error                     // what Store.SetReplaced returns
	noResult   int                       // what Facts.NoResult reads
	slots      []string                  // what Facts.Slots reads
	hosted     []*runnermodel.Run        // the hosted reviews of the project
	moves      orchestrator.Moves        // what Events.Moves reads
	pulls      int                       // what OpenPulls counts
	pullsErr   error                     // why it cannot
	nobody     []orchestrator.Unassigned // what Events.Nobody reads
	free       []string                  // what Events.Free reads
	stuck      []model.Event             // what Events.Stuck reads

	results map[bson.ObjectID]orchestrator.Result // how the runs went

	due        time.Time                // what Events.NextDue reads
	dueAfter   time.Time                // of the last Events.NextDue
	stateSince time.Time                // of the last Store.LastState
	runsSince  time.Time                // of the last Store.Runs
	runsTicks  time.Time                // of the last Store.Runs
	betweenFor *orchestrator.EventQuery // of the last Events.Between
	stuckFor   *orchestrator.StuckQuery // of the last Events.Stuck
}

// newWorld is a project with the sessions s1 and s2 and the tasks DEMO-1 to DEMO-5.
// Its orchestrator is off.
func newWorld(t *testing.T) *world {
	w := &world{
		t: t, project: bson.NewObjectID(), tasks: map[string]*taskmodel.Task{},
		open: []orchestrator.Session{{ID: "s1"}, {ID: "s2"}},
	}
	w.set = *model.NewSettings(w.project)
	for _, key := range []string{"DEMO-1", "DEMO-2", "DEMO-3", "DEMO-4", "DEMO-5"} {
		w.tasks[key] = &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: w.project, Key: key, Title: "Do " + key, Status: taskmodel.StatusTodo}
	}
	w.ctx = project.WithOwnerSession(actor.Set(tenant.Set(context.Background(), "alice"), actor.Actor{ID: "alice", Type: actor.TypeUser}))
	store, facts, events := mocks.NewStore(t), mocks.NewRunFacts(t), mocks.NewEvents(t)
	tasks, sessions, notify := svcmocks.NewTasks(t), svcmocks.NewSessions(t), svcmocks.NewNotifier(t)
	w.settingsStore(store)
	w.runStore(store)
	w.runFacts(facts)
	w.happened(events)
	w.others(tasks, sessions, notify)
	w.cfg = &service.Config{Store: store, Facts: facts, Events: events, Tasks: tasks, Sessions: sessions, Notify: notify, Logger: zap.NewNop(), Now: w.now}
	w.build()
	return w
}

// build makes the service anew after a change of cfg.
func (w *world) build() {
	var err error
	w.svc, err = service.New(w.cfg)
	require.NoError(w.t, err)
}

func (w *world) now() time.Time {
	if w.clock != nil {
		return w.clock()
	}
	return utc.Now().Add(w.skip)
}

func worldInput() *service.Input {
	return &service.Input{On: true, Goal: " demo-1 ", Sessions: []string{"s1"}, Executors: 2, DailyUSD: 5, Heartbeat: 60}
}

func (w *world) save(in *service.Input) { require.NoError(w.t, w.svc.Save(w.ctx, w.project, in)) }

// on states the stored settings of an orchestrator that is on.
func (w *world) on() {
	w.set.On, w.set.Goal, w.set.Sessions, w.set.Executors = true, "DEMO-1", []string{"s1"}, 2
	w.set.DailyUSD, w.set.Heartbeat, w.set.OwnerID, w.set.OnAt = 5, 60, "alice", w.now()
}

// limits states the stored limits of an orchestrator that is on.
func (w *world) limits(daily float64, reviews *float64) {
	w.on()
	w.set.DailyUSD, w.set.ReviewUSD = daily, reviews
}

// spends states what Facts.Day reads: the cost of the work and of the reviews.
func (w *world) spends(work, reviews float64) { w.day.Work.USD, w.day.Reviews.USD = work, reviews }

// runsOf states what Store.Runs reads; Facts.Day finds the first live ones of them.
func (w *world) runsOf(live int, runs ...model.Run) {
	w.read.runs, w.day.Live = runs, nil
	for i := range runs[:live] {
		w.day.Live = append(w.day.Live, runs[i].RunID)
	}
}

// saved is the last write of Store.Save.
func (w *world) saved() saved {
	require.NotEmpty(w.t, w.wrote.saves)
	return w.wrote.saves[len(w.wrote.saves)-1]
}

func (w *world) may(role model.Role) error { return w.svc.MayStart(w.ctx, w.project, role) }

func (w *world) state() *orchestrator.State {
	st, err := w.svc.State(w.ctx, w.project)
	require.NoError(w.t, err)
	return st
}

func (w *world) kinds() []model.Notice {
	out := make([]model.Notice, 0, len(w.notices))
	for _, n := range w.notices {
		out = append(out, n.Kind)
	}
	return out
}

func (w *world) wake() service.Next {
	w.t.Helper()
	next, err := w.svc.Wake(w.ctx, w.project, nil)
	require.NoError(w.t, err)
	return next
}
