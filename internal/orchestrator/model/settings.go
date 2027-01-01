// Package model holds the orchestrator settings of a project and the runs it
// is responsible for.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Defaults and bounds of the settings.
const (
	DefaultExecutors = 2
	MaxExecutors     = 10
	DefaultHeartbeat = 60 // minutes
	MinHeartbeat     = 1
	MaxHeartbeat     = 24 * 60
	MaxDailyUSD      = 10_000
	MaxSessions      = 20
)

// What the hand-out of work may give. HandOutAll is also the value of older records.
const (
	HandOutAll  = ""
	HandOutGoal = "goal" // the goal and its subtasks
	HandOutOff  = "off"
)

// Settings is what the owner decided about the orchestrator of one project. A
// project without a record has it off.
type Settings struct {
	TenantID  string        `bson:"tenantID,omitempty"`
	ProjectID bson.ObjectID `bson:"projectID"`
	On        bool          `bson:"on"`
	Paused    bool          `bson:"paused"`
	// Goal is the key of the task the orchestrator works towards.
	Goal string `bson:"goal"`
	// Sessions are the ids of the open sessions it may hand tasks to.
	Sessions []string `bson:"sessions"`
	// Reviewers are the ids of the open sessions that only review: they never
	// get a task to do. No session is in both lists.
	Reviewers []string `bson:"reviewers,omitempty"`
	// TakenOut are the sessions a person took out: iamhero does not pick them up again.
	TakenOut []string `bson:"takenOut,omitempty"`
	// HandOut limits the hand-out of work that nobody has: see HandOutAll.
	HandOut string `bson:"handOut,omitempty"`
	// Executors is how many runs it started may be live at once.
	Executors int `bson:"executors"`
	// DailyUSD is what its runs may cost in one UTC day, and with them the
	// reviews that iamhero starts while ReviewUSD is nil.
	DailyUSD float64 `bson:"dailyUSD"`
	// ReviewUSD is what those reviews may cost in one UTC day, nil when they have
	// no limit of their own.
	ReviewUSD *float64 `bson:"reviewUSD,omitempty"`
	// Heartbeat is the longest time without a wake-up, in minutes.
	Heartbeat int `bson:"heartbeat"`
	// OwnerID is the person who saved the settings last: they get the notices.
	OwnerID string `bson:"ownerID"`
	// The UTC days (2006-01-02) the owner was told of a budget last: see Told.
	ToldDay          string `bson:"toldDay"`
	WarnedDay        string `bson:"warnedDay,omitempty"`
	ReviewsToldDay   string `bson:"reviewsToldDay,omitempty"`
	ReviewsWarnedDay string `bson:"reviewsWarnedDay,omitempty"`
	// LimitSince is when the limit of a notice was set: see Since.
	LimitSince map[Notice]time.Time `bson:"limitSince,omitempty"`
	// ClosedDay is the last UTC day whose budgets were looked at after its end.
	ClosedDay string `bson:"closedDay,omitempty"`
	// OnAt is when it was switched on last: nothing older wakes it.
	OnAt time.Time `bson:"onAt,omitempty"`
	// WokenAt and WokenBy are the last step of the owner that starts a run by
	// itself: switched on, another goal, resumed.
	WokenAt time.Time `bson:"wokenAt,omitempty"`
	WokenBy EventKind `bson:"wokenBy,omitempty"`
	// NotStarted says why the last wake-up started no run, "" when one started.
	NotStarted string `bson:"notStarted,omitempty"`
	// CheckedAt is when a heartbeat last found nothing new that is stuck and so
	// started no run. CheckedKnown is how many stuck things it saw that a run was
	// told of already.
	CheckedAt    time.Time `bson:"checkedAt,omitempty"`
	CheckedKnown int       `bson:"checkedKnown,omitempty"`
	UpdatedAt    time.Time `bson:"updatedAt"`
	// Version goes up by one with every change of the settings and every pause: a
	// write names the version it read. 0: no record, or none changed since iamhero
	// counts.
	Version int64 `bson:"version,omitempty"`
	// Changes are the newest MaxChanges changes of the settings, the oldest first.
	Changes []Change `bson:"changes,omitempty"`
}

// NewSettings are the settings of a project nobody has set up.
func NewSettings(projectID bson.ObjectID) *Settings {
	return &Settings{ProjectID: projectID, Executors: DefaultExecutors, Heartbeat: DefaultHeartbeat}
}

// Role is what a run does for the orchestrator.
type Role string

// Roles.
const (
	RoleOrchestrator Role = "orchestrator"
	RoleExecutor     Role = "executor"
	RoleReview       Role = "review"
)

// Run is one agent run the orchestrator is responsible for: its own, or one it
// started. The run itself is kept by the runner domain. Its own session stays and
// has many turns, the ticks: each is a Run here, the first with the id of the session.
type Run struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	RunID     bson.ObjectID `bson:"runID"`
	Role      Role          `bson:"role"`
	TaskKey   string        `bson:"taskKey"`
	// TaskID is that task; its page events tell when the run changes.
	TaskID bson.ObjectID `bson:"taskID,omitempty"`
	At     time.Time     `bson:"at"`
	// Through is up to when the events of the project were read for the first
	// message of an own run: the next one names those from then on.
	Through time.Time `bson:"through,omitempty"`
	// Letters are the messages that the run was given. One stays unread until such a run
	// finished its turn, however late it was stored.
	Letters []bson.ObjectID `bson:"letters,omitempty"`
	// EndedAt is set once, when the run is over.
	EndedAt time.Time `bson:"endedAt,omitempty"`
	// Replaced is why a new session took over from this one.
	Replaced string `bson:"replaced,omitempty"`
	// Log is what an own run did; nil on a run it started, on one from before
	// the log, and wherever the list of runs is read for something else.
	Log  *Log `bson:"log,omitempty"`
	Turn `bson:",inline"`
}

// Spent is what runs cost in a day.
type Spent struct {
	USD float64 `bson:"usd"`
	// Recent is the part of USD of the last hours.
	Recent float64 `bson:"recent"`
	// UnpricedTokens is work whose model has no price: above zero, USD is a
	// lower bound.
	UnpricedTokens int64 `bson:"unpricedTokens"`
	// UnpricedRuns counts runs whose price is missing in part or whole, as of
	// a session with a model that has none: above zero, USD is a lower bound as well.
	UnpricedRuns int `bson:"unpricedRuns"`
}

// Plus is what both cost.
func (s Spent) Plus(o Spent) Spent {
	return Spent{USD: s.USD + o.USD, Recent: s.Recent + o.Recent, UnpricedTokens: s.UnpricedTokens + o.UnpricedTokens, UnpricedRuns: s.UnpricedRuns + o.UnpricedRuns}
}

// Day is what a project's orchestrator did in a day.
type Day struct {
	Live []bson.ObjectID // the runs that are not over
	// Work is what the orchestrator's own runs and the ones it started cost,
	// Reviews what the reviews that iamhero starts did.
	Work, Reviews Spent
	// Own is the part of Work that its sessions which stay cost.
	Own Spent
}
