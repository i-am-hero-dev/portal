// Package orchestrator holds what the owner decided about the agent that runs a
// project: on or off, its goal, its limits, a pause. It decides whether a run
// may start; the runner domain runs it.
package orchestrator

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Errors of the package. The ones of MayStart say why no run starts.
var (
	ErrOwnerOnly = errx.Forbidden("only the owner can change the orchestrator, on the project page")
	ErrOff       = errx.Conflict("the orchestrator of this project is off")
	ErrPaused    = errx.Conflict("the orchestrator of this project is paused")
	ErrLimit     = errx.Conflict("the orchestrator of this project spent its limit for today")
	ErrRunning   = errx.Conflict("an orchestrator run of this project is live")
	ErrExecutors = errx.Conflict("the orchestrator has as many live runs as it may")
	ErrRaise     = errx.Forbidden("the daily limit can only be lowered here: the owner raises it on the settings page of the orchestrator")
	ErrSplit     = errx.Forbidden("the reviews have no limit of their own yet: only the owner gives them one, on the settings page of the orchestrator")
	ErrChanged   = errx.Conflict("the orchestrator settings changed meanwhile and nothing was saved: load them again")
	ErrNoRun     = errx.NotFound("the orchestrator of this project has no such run")
	ErrNotYours  = errx.Forbidden("only the person whose computer hosted the run can read what it called")
	ErrNoResult  = errx.Conflict("the last runs of this task ended without a hand-over and nothing on it changed since")
)

// Store keeps the settings and the list of runs.
type Store interface {
	// Get returns the settings in the tenant of ctx, new ones when there are none.
	Get(ctx context.Context, projectID bson.ObjectID) (*model.Settings, error)
	// Save replaces everything but the days of the notices, Changes and, unless how says so, Paused.
	// ErrChanged when the stored Version is not the one of s: somebody changed
	// them since they were read.
	Save(ctx context.Context, s *model.Settings, how *Saving) error
	// SetPaused stores the pause and keeps the change, nil = there is none.
	// ErrChanged when the stored Version is not the one of old.
	SetPaused(ctx context.Context, old *model.Settings, paused bool, change *model.Change) error
	// Active returns the settings that are on and not paused, of one tenant or
	// with "" of all.
	Active(ctx context.Context, tenantID string) ([]model.Settings, error)
	// SetNotStarted keeps why no run started, "" for one that did.
	SetNotStarted(ctx context.Context, projectID bson.ObjectID, why string) error
	// SetChecked keeps when a heartbeat found nothing new, and how many stuck
	// things it saw that a run knows of.
	SetChecked(ctx context.Context, projectID bson.ObjectID, at time.Time, known int) error
	// MarkTold notes that the owner was told on this UTC day of the limit set at since.
	// Nothing changes when the limit is another one now.
	MarkTold(ctx context.Context, projectID bson.ObjectID, n model.Notice, day string, since time.Time) error
	// CloseDay stores the ClosedDay.
	CloseDay(ctx context.Context, projectID bson.ObjectID, day string) error
	AddRun(ctx context.Context, r *model.Run) error
	// Carriers returns the runs that were given any of these messages.
	Carriers(ctx context.Context, projectID bson.ObjectID, letters []bson.ObjectID) ([]model.Run, error)
	// SetReplaced says why a session was replaced; the first reason stays.
	SetReplaced(ctx context.Context, runID bson.ObjectID, why string) error
	// DropRun forgets a run that was recorded and then not started.
	DropRun(ctx context.Context, runID bson.ObjectID) error
	// Runs returns the runs that are not over or were recorded or ended since a
	// moment, the newest first. Of the later ticks of a session, whose first one
	// stands for it, only those since ticks: there can be thousands a month.
	Runs(ctx context.Context, projectID bson.ObjectID, since, ticks time.Time) ([]model.Run, error)
	// OwnRuns returns up to limit runs of the orchestrator itself that read the
	// events from a moment or later and started before another, the newest first.
	OwnRuns(ctx context.Context, projectID bson.ObjectID, from, before time.Time, limit int) ([]model.Run, error)
	// EndRun notes that a run is over, once, with the tick that was open in it, and returns its project; false for
	// a run that no orchestrator is responsible for.
	EndRun(ctx context.Context, runID bson.ObjectID, at time.Time) (bson.ObjectID, bool, error)
	// EndTick stores the end of a tick whose turn ended well: EndedAt and its Turn.
	// False when it was stored before.
	EndTick(ctx context.Context, r *model.Run) (bool, error)
	// ProjectOf returns the project whose orchestrator answers for the run, false
	// when none does.
	ProjectOf(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error)
	// TickCost returns what the session of a tick had cost before it.
	TickCost(ctx context.Context, runID bson.ObjectID) (float64, error)
	// LastState returns the newest tick since a moment that left a state, nil when
	// none did.
	LastState(ctx context.Context, projectID bson.ObjectID, since time.Time) (*model.Run, error)
	// LastRun returns the newest run of the role, nil when there is none.
	LastRun(ctx context.Context, projectID bson.ObjectID, role model.Role) (*model.Run, error)
	// OpenLogs returns up to limit runs of all tenants whose log is open, the
	// newest first.
	OpenLogs(ctx context.Context, limit int) ([]OpenLog, error)
	// SetSteps replaces the steps of an open log, and closes it when l is closed.
	SetSteps(ctx context.Context, runID bson.ObjectID, l *model.Log) error
	// RunLog returns the log of one run with what woke it, without its steps; nil
	// when none is kept.
	RunLog(ctx context.Context, runID bson.ObjectID) (*model.Log, error)
	// LoggedRuns returns up to limit own runs that started from a moment on (zero:
	// all) and come after the cursor, with their logs, the newest first.
	LoggedRuns(ctx context.Context, projectID bson.ObjectID, since time.Time, before RunCursor, limit int) ([]model.Run, error)
	// OwnRun returns one own run of the project with its log, or ErrNoRun.
	OwnRun(ctx context.Context, projectID, runID bson.ObjectID) (*model.Run, error)
}

// OpenLog is a run whose log is not read to its end.
type OpenLog struct {
	model.Run `bson:",inline"`
	TenantID  string `bson:"tenantID"`
}

// Calls reads what the agent of a run did.
type Calls interface {
	// SessionCalls returns the tool calls and their answers after one position of the
	// session up to another, 0 = its end, the oldest first; whole: nothing is missing
	// between them, or up to the end of the agent.
	SessionCalls(ctx context.Context, runID bson.ObjectID, after, upTo int64) (calls []runnermodel.SessionEvent, whole bool, err error)
}

// RunFacts reads what other domains know about runs.
type RunFacts interface {
	Seats
	// Day returns which of the runs are not over, and what the project's
	// orchestrator cost in the 24 hours from a moment: these runs and its
	// Reviews. What was spent from recent on is told apart.
	Day(ctx context.Context, projectID bson.ObjectID, runs []model.Run, reviews []*runnermodel.Run, from, recent time.Time) (*model.Day, error)
	// Reviews returns the reviews active since a moment that iamhero started by
	// itself, of tasks the orchestrator started a run on before, however long ago,
	// and every hosted review of a commit of the project.
	Reviews(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*runnermodel.Run, error)
	// ReviewPaidBy returns the project whose budget pays for the run, false when it is no
	// review that names one.
	ReviewPaidBy(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error)
	// Slots returns the places of live runs that start with prefix.
	Slots(ctx context.Context, prefix string) ([]string, error)
	// ReviewsAll: iamhero has every hand-over of the project reviewed by itself.
	ReviewsAll(ctx context.Context, projectID bson.ObjectID) (bool, error)
	// NoResult counts the newest runs in a row that an orchestrator started on
	// the task, that are over without a hand-over, and since whose start nobody
	// but a run changed the task. It counts up to limit.
	NoResult(ctx context.Context, projectID, taskID bson.ObjectID, limit int) (int, error)
	// Live says how a live run is doing, for the person in ctx.
	Live(ctx context.Context, runID bson.ObjectID) (*LiveRun, error)
	// Results says how each of the runs went, by its id; one not stored any more is missing.
	Results(ctx context.Context, runIDs []bson.ObjectID) (map[bson.ObjectID]Result, error)
}

// StuckQuery asks what stands still in a project at a moment.
type StuckQuery struct {
	ProjectID        bson.ObjectID
	ProjectKey, Goal string
	At               time.Time
	// Holds is the commit that keeps the release back, nil when none does.
	// HoldsTasks are its tasks: with somebody on one of them it is not stuck.
	Holds      *model.Event
	HoldsTasks []string
}

// Events reads what happened in a project from what other domains store. No
// copy is kept: an event cannot be lost with a message about it.
type Events interface {
	Declines
	// Between returns the events that wake the orchestrator, the oldest first.
	// Its own steps are left out. Letters are the messages to it alone.
	Between(ctx context.Context, q *EventQuery) ([]model.Event, error)
	Letters(ctx context.Context, q *EventQuery) ([]model.Event, error)
	// NextDue returns when the next assignment, review or defer date of the
	// project runs out after a moment; zero when none does.
	NextDue(ctx context.Context, projectID bson.ObjectID, after time.Time) (time.Time, error)
	// Stuck returns what stands still in the project, the oldest first. Nothing
	// is left out because a run knows of it.
	Stuck(ctx context.Context, q *StuckQuery) ([]model.Event, error)
	// Moves returns the tasks of the project that wait, unclaimed, for a busy one
	// of the sessions, and which of the sessions are free.
	Moves(ctx context.Context, projectID bson.ObjectID, sessions []string, at time.Time) (*Moves, error)
	// Nobody returns the tasks of the project that can be started and that nobody has,
	// critical ones first, then by step, priority and age.
	Nobody(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]Unassigned, error)
	// Backs returns those of the tasks that a review sent back and nobody handed over
	// again, with the author of the reviewed commit. sessions get tasks in the project.
	Backs(ctx context.Context, taskIDs []bson.ObjectID, sessions []string, at time.Time) (map[bson.ObjectID]*model.Back, error)
	// UnheldBacks returns the tasks that a review sent back and that nobody has, though
	// somebody could work on them now: with the owner, on hold, behind another task or
	// before an open decision they wait for that. sessions get tasks in the project.
	UnheldBacks(ctx context.Context, q *StuckQuery, sessions []string) ([]UnheldBack, error)
	// Seen reports whether the session of the assignment has its message and is not gone.
	Seen(ctx context.Context, a *taskmodel.Assignment, sessions []string, at time.Time) (bool, error)
	WorkEvents
	// Free returns which of the sessions could take a task.
	Free(ctx context.Context, sessions []string, at time.Time) ([]string, error)
	// SentBack reports whether the newest verdict of the task is a back that still stands.
	SentBack(ctx context.Context, t *taskmodel.Task) (bool, error)
	// Told returns what woke the own runs that read the events after a moment and
	// finished their turn.
	Told(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]model.Run, error)
	// Handled returns which of the own runs finished their turn or were
	// stopped by the owner. The events of any other run are named again.
	Handled(ctx context.Context, runIDs []bson.ObjectID) ([]bson.ObjectID, error)
	// Finished returns which of the agent runs exited well. A stopped one is not among them.
	Finished(ctx context.Context, runIDs []bson.ObjectID) ([]bson.ObjectID, error)
}

// Status is what the project page shows in the header of the card.
type Status string

// Statuses.
const (
	StatusOff     Status = "off"
	StatusPaused  Status = "paused"
	StatusLimit   Status = "stopped: day budget"
	StatusRunning Status = "running"
	StatusWaiting Status = "waiting"
)

// State is the orchestrator of a project now.
type State struct {
	Settings *model.Settings
	Status   Status
	// Today is what the day cost: Work, the orchestrator's own runs and the ones
	// it started, and Reviews, those that iamhero starts by itself.
	Today, Work, Reviews model.Spent
	// At is when it was read; the spending is that of its UTC day.
	At time.Time
	// Running is the live run of the orchestrator itself, Executors how many
	// live runs it started. Reviews that iamhero starts by itself are not among
	// them, only in Today.
	Running *model.Run
	// Session is the first tick of its live session, which stays between two runs:
	// Running is nil while it waits. Live is how it is doing, nil without one.
	Session   *model.Run
	Live      *LiveRun
	Executors int
	// Price is what its own work costs, also before it was one session.
	Price Price
	// HostsReviews: a runner of its owner hosts Codex sessions that review a
	// commit. Read only while the orchestrator is on. Reviewing is how many of
	// them review one of the project now, whoever started them.
	HostsReviews bool
	Reviewing    int
	// Last is its newest own run, nil when it never ran.
	Last *model.Run
	// ReviewsAll: iamhero has every hand-over reviewed by itself. Read only
	// while the orchestrator is on.
	ReviewsAll bool
	// Mine: its runs are on the computers of the person in ctx, who alone can
	// open their sessions.
	Mine bool
}

// NoReviewer: a hand-over waits for a person, unless the tier of the task asks
// for a review. The orchestrator reviews nothing itself.
func (s *State) NoReviewer() bool {
	return s.Settings.On && !s.ReviewsAll && !s.HostsReviews && len(s.Settings.Sessions)+len(s.Settings.Reviewers) == 0
}
