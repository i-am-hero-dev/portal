package model

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Repair says what hosted runs that resolve the conflict of the task's approved pull
// request may do while the task stays in review. Which run repairs a pull request is
// decided elsewhere (one document per pull request). This part is on the task, because a
// session's claim or a hold and the start of a run exclude each other by writes of one
// document. At most one of Grant, Started and Handoff is set.
type Repair struct {
	// Grant is the run that may start its agent. A claim, a hold and a move out of review
	// remove it in their own write, and a run gets it once in its life: a run that lost it
	// never starts, however late its runner asks and whatever was released since.
	Grant *bson.ObjectID `bson:"grant,omitempty"`
	// Started is the run whose agent works on the task; claims are refused meanwhile.
	Started *bson.ObjectID `bson:"started,omitempty"`
	// Handoff is set while a run that is over gives the task back; no run gets a grant then.
	Handoff *RepairHandoff `bson:"handoff,omitempty"`
	// Runs had their grant, or ended without one. A few per task (two runs a pull request
	// a day).
	Runs []bson.ObjectID `bson:"runs,omitempty"`
	// Over are the runs whose hand-over was decided: a late try of one does nothing.
	Over []bson.ObjectID `bson:"over,omitempty"`
}

// RepairHandoff is who hands the task over: the run, and the number of the try. A later
// try of the run takes over from an earlier one, never the other way round.
type RepairHandoff struct {
	RunID bson.ObjectID `bson:"runID"`
	Try   int64         `bson:"try"`
}

// Decided: the hand-over of the run was decided.
func (r *Repair) Decided(runID bson.ObjectID) bool { return r != nil && slices.Contains(r.Over, runID) }

// Holds: the run may start or has started.
func (r *Repair) Holds(runID bson.ObjectID) bool {
	return r != nil && (r.Grant != nil && *r.Grant == runID || r.Started != nil && *r.Started == runID)
}

// Had: the run had its grant or ended; it gets none any more.
func (r *Repair) Had(runID bson.ObjectID) bool { return r != nil && slices.Contains(r.Runs, runID) }

// Busy: some run may start, works, or hands the task over.
func (r *Repair) Busy() bool {
	return r != nil && (r.Grant != nil || r.Started != nil || r.Handoff != nil)
}
