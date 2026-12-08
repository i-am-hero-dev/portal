package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StartSlack lets an interval reach back a few seconds before the claim
// event: the assistant turn that CALLS claim_task is stamped when the model
// answered, slightly before the hook of the finished tool call arrives.
const StartSlack = 5 * time.Second

// Interval is one stretch of a session that worked on one task: from the
// claim_task of the task until its release_task (or the end of the
// session). One session often works on several tasks one after another, so
// a session has several intervals, and a transcript is shown on each task
// only for the turns inside that task's intervals.
type Interval struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	SessionID string        `bson:"sessionID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	TaskKey   string        `bson:"taskKey"`
	From      time.Time     `bson:"from"`
	// To is nil while the session is still bound to the task.
	To *time.Time `bson:"to,omitempty"`
}

// Covers reports whether a turn made at `at` belongs to the interval.
func (iv *Interval) Covers(at time.Time) bool {
	if at.Before(iv.From.Add(-StartSlack)) {
		return false
	}
	return iv.To == nil || !at.After(*iv.To)
}

// SelectTurns returns the indexes of times (ascending) that fall inside at
// least one interval, in order. With no intervals nothing is selected.
func SelectTurns(times []time.Time, ivs []Interval) []int {
	var out []int
	for i, at := range times {
		for j := range ivs {
			if ivs[j].Covers(at) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// TaskIntervals keeps the intervals of one task.
func TaskIntervals(ivs []Interval, taskID bson.ObjectID) []Interval {
	var out []Interval
	for _, iv := range ivs {
		if iv.TaskID == taskID {
			out = append(out, iv)
		}
	}
	return out
}

// SessionSummary is one row of a task's Sessions panel and of the MCP
// list_task_sessions answer: a session that worked on the task.
type SessionSummary struct {
	SessionID string
	Machine   string
	Cwd       string
	StartedAt time.Time
	LastAt    time.Time
	// Turns counts the turns of this session inside the task's intervals;
	// TotalTurns counts the whole session.
	Turns      int
	TotalTurns int
	// State is the liveness of the session now (active, paused or idle).
	State LivenessState
}

// TurnsQuery asks for one page of a transcript.
type TurnsQuery struct {
	SessionID string
	// TaskID or TaskKey scope the page to that task's intervals; with
	// neither, the whole session is returned (allowed only when the caller
	// can see some task the session worked on).
	TaskID  *bson.ObjectID
	TaskKey string
	// Whole returns every turn of the session, not only the task's share.
	Whole  bool
	Offset int
	Limit  int
}

// TurnsPage is one page of turns.
type TurnsPage struct {
	Session SessionSummary
	Turns   []Turn
	// Total is the number of turns in scope; Offset is where the page starts.
	Total  int
	Offset int
	// Next is the offset of the next page, 0 when this was the last one.
	Next int
}
