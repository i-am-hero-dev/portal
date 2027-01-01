// Package model holds the lane of a pull request: the one document that decides which
// conflict-repair run owns the pull request, how far it got, and how many runs the pull
// request was given on its UTC day. Every step is a conditional write of this document, and
// the task carries the right of the run to start, which a claim or a hold takes away (task
// model Repair).
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// RunsPerDay is how many repair runs one pull request gets in one UTC day, over all its
// heads: a run whose push conflicts again gets one more try, then a session takes over.
const RunsPerDay = 2

// Timeout is how long a reserved run may wait for a runner to take it. After that the
// lane ends and the task goes back to a session.
const Timeout = 10 * time.Minute

// Phases of a lane. Free (no run) is "" or done.
const (
	// Reserved: a look won the lane; the run is not registered or inserted yet.
	Reserved = "reserved"
	// Made: the run is registered for the budget; it is inserted only now, so a runner
	// never finds a run whose lane is not made.
	Made = "made"
	// Started: the runner was allowed to start the agent.
	Started = "started"
	// Ending: the run is over, timed out or was never made; the hand-over is to do.
	Ending = "ending"
	// Done: handed over; a newer look may take the lane again.
	Done = "done"
)

// Unfinished are the phases in which a run owns the lane.
var Unfinished = []string{Reserved, Made, Started, Ending}

// Lane is the document of repair_lanes, one per tenant, repo and pull request.
type Lane struct {
	TenantID string `bson:"tenantID"`
	// Repo is owner/name in lower case: GitHub names are not case sensitive.
	Repo string `bson:"repo"`
	PR   int    `bson:"pr"`
	// Day (YYYY-MM-DD, UTC) and Count: the runs given on that day.
	Day   string `bson:"day"`
	Count int    `bson:"count"`
	// The run that owns the lane, or owned it last.
	RunID     bson.ObjectID `bson:"runID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	TaskKey   string        `bson:"taskKey"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Head      string        `bson:"head"`
	Phase     string        `bson:"phase"`
	// At: when the lane was won.
	At time.Time `bson:"at"`
	// Deadline: a run that no runner took by then is cancelled; a lease that came first wins.
	Deadline time.Time `bson:"deadline"`
	// HandoffUntil leases the hand-over to one caller at a time.
	HandoffUntil *time.Time `bson:"handoffUntil,omitempty"`
	// HandoffTry counts the tries of hand-overs of this lane; it never goes back. Only the
	// newest one can write done.
	HandoffTry int64 `bson:"handoffTry,omitempty"`
	// Why the head got no run ("" when a run ended): what the send-back says.
	Why string `bson:"why,omitempty"`
	// Left: the pull request had left Head before an agent was started for it. Nothing was
	// tried, so the hand-over judges the head of now, also when that is Head again.
	Left bool `bson:"left,omitempty"`
	// Look is a head that the hand-over found newer than the run's and that is still to be
	// judged: kept until the judgement went through, so a crash does not lose it.
	Look string `bson:"look,omitempty"`
}

// Owned: a run owns the lane.
func (l *Lane) Owned() bool {
	for _, p := range Unfinished {
		if l.Phase == p {
			return true
		}
	}
	return false
}

// DayOf is the UTC day of t that the quota counts in.
func DayOf(t time.Time) string { return t.UTC().Format(time.DateOnly) }
