// Package service applies the owner's orchestrator settings.
package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// runWindow: how long after its end a run is read, for a late price; a live one is always read.
const runWindow = 30 * 24 * time.Hour

// tickWindow: a tick a session works on, or worked on last, can be from yesterday.
const tickWindow = 24 * time.Hour

// Tasks finds the goal.
type Tasks interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// Sessions lists the open sessions that work in a project.
type Sessions interface {
	OpenSessions(ctx context.Context, projectID bson.ObjectID) ([]orchestrator.Session, error)
	// Session reads one session by its id, however many are newer; nil when unknown.
	Session(ctx context.Context, projectID bson.ObjectID, sessionID string) (*orchestrator.Session, error)
	// SessionsByID is Session for many ids in one read; unknown ones are left out.
	SessionsByID(ctx context.Context, projectID bson.ObjectID, ids []string) ([]orchestrator.Session, error)
}

// Notifier tells the owner that a day budget is nearly or wholly used.
type Notifier interface {
	Budget(ctx context.Context, set *model.Settings, n *orchestrator.BudgetNotice) error
}

// OwnRuns starts a project's orchestrator run.
type OwnRuns interface {
	// Ready refuses when no machine of the person in ctx can take a run now.
	Ready(ctx context.Context, projectID bson.ObjectID) error
	StartOrchestrator(ctx context.Context, in *runner.OrchestratorStart) error
	// StartTick gives the live session its next message, FinishSession ends it and keeps why.
	// Both refuse with runner.ErrNotIdle when it does not wait for one.
	StartTick(ctx context.Context, runID, tickID bson.ObjectID, text string) error
	FinishSession(ctx context.Context, runID bson.ObjectID, why string) error
	// Watch has a live run watched, and ends a turn that hangs: closed = the run is over now.
	Watch(ctx context.Context, runID bson.ObjectID) (closed bool, err error)
}

// ExecutorRuns starts a run that works on a task.
type ExecutorRuns interface {
	StartExecutor(ctx context.Context, in *runner.ExecutorStart) error
}

// RunStopper stops an orchestrator run.
type RunStopper interface {
	StopOrchestrator(ctx context.Context, runID bson.ObjectID) error
}

// Releases says which commit of a project may ship, and what holds it back.
type Releases interface {
	Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error)
}

// Config holds the dependencies.
type Config struct {
	Store    orchestrator.Store
	Facts    orchestrator.RunFacts
	Tasks    Tasks
	Sessions Sessions
	// Notify is nil where nobody is told.
	Notify Notifier
	// Own starts the orchestrator itself, Executors the runs that work for it,
	// Stopper stops the first; nil where that is not done.
	Own       OwnRuns
	Executors ExecutorRuns
	Stopper   RunStopper
	// Hosted reports whether a runner of the person in ctx hosts Codex sessions
	// that review a commit; nil = none does.
	Hosted func(ctx context.Context) (bool, error)
	// Changed wakes the open pages of a project; nil = nobody listens.
	Changed func(ctx context.Context, tenantID string, projectID bson.ObjectID)
	// Wake has the waiter look whether a run should start, and keep the notices that
	// are still to be sent; nil = nobody does.
	Wake func(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice)
	// Events is what happened and who works on what.
	Events orchestrator.Events
	Asks   orchestrator.Asks // which sessions asked for work; nil = none can
	Mail   agentmsg.Storage  // for Tell; nil = it takes no messages
	Admit  Lock              // one Tell of a project at a time; nil = no guard, where nobody sends
	// HandOuts gives out what a review sent back, and knows which sessions work in the
	// project; nil = only the runs do, and no open session counts as a reader.
	HandOuts orchestrator.HandOuts
	// MayStart is handout.Hands.StartStep for CriticalStep, where the hub has no HandOuts.
	MayStart   func(context.Context, *taskmodel.Task) (settle bool, err error)
	HandBudget time.Duration // how long that may take in one look; 0 = 20 seconds
	// Readers is nil where nobody looks for one.
	Readers *Readers
	// Releases is what the heartbeat asks about main; nil = it does not.
	Releases Releases
	// Calls is what ReadLogs reads; needed only where that is called.
	Calls orchestrator.Calls
	// Now is the clock; nil means utc.Now.
	Now    func() time.Time
	Logger *zap.Logger
}

// Validate checks the dependencies.
func (c *Config) Validate() error {
	if c.Store == nil || c.Facts == nil || c.Events == nil || c.Tasks == nil || c.Sessions == nil || c.Logger == nil {
		return errors.New("orchestrator: the store, facts, events, tasks, sessions and logger are required")
	}
	return nil
}

// Service is the orchestrator settings service.
type Service struct {
	cfg Config
	now func() time.Time
}

// New creates the service.
func New(cfg *Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Service{cfg: *cfg, now: cfg.Now}
	if s.now == nil {
		s.now = utc.Now
	}
	return s, nil
}

// State is the orchestrator of the project now, from stored data only.
func (s *Service) State(ctx context.Context, projectID bson.ObjectID) (*orchestrator.State, error) {
	st, err := s.stateAt(ctx, projectID, s.now())
	if now := s.now(); err == nil && !dayStart(now).Equal(dayStart(st.At)) {
		return s.stateAt(ctx, projectID, now) // a new day began meanwhile: its budgets are unused
	}
	return st, err
}

// FreeSessions returns those of the sessions that are open in the project and
// could take a task now.
func (s *Service) FreeSessions(ctx context.Context, projectID bson.ObjectID, ids []string) ([]orchestrator.Session, error) {
	open, err := s.awake(ctx, projectID)
	if err != nil {
		return nil, err
	}
	free, err := s.cfg.Events.Free(ctx, ids, s.now())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(open), func(o orchestrator.Session) bool { return !slices.Contains(free, o.ID) }), nil
}

func (s *Service) stateAt(ctx context.Context, projectID bson.ObjectID, now time.Time) (*orchestrator.State, error) {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	st := &orchestrator.State{Settings: set, At: now, Mine: set.OwnerID == actor.OwnerOr(ctx, tenant.MustGet(ctx))}
	if set.On {
		if st.ReviewsAll, err = s.cfg.Facts.ReviewsAll(ctx, projectID); err != nil {
			return nil, err
		}
		if s.cfg.Hosted != nil {
			if st.HostsReviews, err = s.cfg.Hosted(actor.WithOwner(ctx, set.OwnerID)); err != nil {
				return nil, err
			}
		}
	}
	if st.Last, err = s.cfg.Store.LastRun(ctx, projectID, model.RoleOrchestrator); err != nil {
		return nil, err
	}
	day := dayStart(now)
	var runs []model.Run
	var reviews []*runnermodel.Run
	g, gctx := errgroup.WithContext(ctx) // the two long reads of the card
	g.Go(func() (err error) {
		runs, err = s.cfg.Store.Runs(gctx, projectID, day.Add(-runWindow), day.Add(-tickWindow))
		return err
	})
	g.Go(func() (err error) {
		reviews, err = s.cfg.Facts.Reviews(gctx, projectID, day)
		return err
	})
	if err = g.Wait(); err != nil {
		return nil, err
	}
	did, err := s.cfg.Facts.Day(ctx, projectID, sessions(runs), reviews, day, rateFrom(now))
	if err != nil {
		return nil, err
	}
	st.Work, st.Reviews, st.Today = did.Work, did.Reviews, did.Work.Plus(did.Reviews)
	for _, r := range reviews {
		if r.CommitReview != nil && r.Live {
			st.Reviewing++
		}
	}
	for i := range runs {
		r := &runs[i]
		switch {
		case !slices.Contains(did.Live, r.RunID):
		case r.Role != model.RoleOrchestrator:
			st.Executors++
		case st.Session == nil:
			st.Session = r
		}
	}
	if st.Session != nil {
		if st.Live, err = s.cfg.Facts.Live(ctx, st.Session.RunID); err != nil {
			return nil, err
		}
		if !st.Live.Idle {
			st.Running = tickOf(runs, st.Live, st.Session)
		}
	}
	st.Status = status(st)
	st.Price, err = s.price(ctx, runs, day, did.Own.USD)
	return st, err
}

func status(st *orchestrator.State) orchestrator.Status {
	switch {
	case !st.Settings.On:
		return orchestrator.StatusOff
	case st.Settings.Paused:
		return orchestrator.StatusPaused
	case st.Daily().Used():
		return orchestrator.StatusLimit
	case st.Running != nil && !st.Live.TurnOver():
		return orchestrator.StatusRunning
	}
	return orchestrator.StatusWaiting
}

func dayStart(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }
