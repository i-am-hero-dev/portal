package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StatusHold is the status of a task that waits for something: as long as a
// HeldReason stands. When the last one goes, the task is back in HeldFrom. Like
// StatusSomeday it is built in and no part of a project's workflow. StatusHistory
// has only moves of the workflow; those to hold and back are in HeldLog.
const StatusHold = "hold"

// WorkStatus is where the task is in its workflow: for a task on hold the status
// it goes back to. Rules about what may happen to a task ask this; lists, counts
// and filters ask Status.
func (t *Task) WorkStatus() string {
	switch {
	case t.Status != StatusHold:
		return t.Status
	case t.HeldFrom == "": // a workflow had a status of this name once
		return StatusTodo
	}
	return t.HeldFrom
}

// PutOnHold moves an open task to StatusHold.
func (t *Task) PutOnHold() {
	if t.Status != StatusHold && t.CanBeHeld() {
		t.HeldFrom, t.Status = t.Status, StatusHold
	}
}

// EndHold moves the task back and reports whether it was on hold.
func (t *Task) EndHold() bool {
	held := t.Status == StatusHold
	t.Status, t.HeldFrom = t.WorkStatus(), ""
	return held
}

// Kinds of HeldReason.
const (
	HeldQuestion = "owner_question" // Ref: the question's id
	HeldDeploy   = "deploy"         // Ref: the commit that has to be live
	HeldWindow   = "prod_window"    // Text: what is measured; Until: when it ends; Ref: the review comment that asked for it, "" by hand
	HeldTask     = "task"           // Ref: the key of the open task
	HeldDecision = "decision"       // Ref: the comment of type decision, or the question, that has no answer yet; Text
	HeldOther    = "other"          // Text
)

// HeldReason is one thing a task waits for.
type HeldReason struct {
	Kind  string     `bson:"kind"            json:"kind"`
	Ref   string     `bson:"ref,omitempty"   json:"ref,omitempty"`
	Text  string     `bson:"text,omitempty"  json:"text,omitempty"`
	Until *time.Time `bson:"until,omitempty" json:"until,omitempty"`
	// TaskID is the task Ref names, for kind task.
	TaskID bson.ObjectID `bson:"taskID,omitempty" json:"-"`
	// By is the model that waits for the answer to a decision comment, "" when a person
	// put the hold.
	By string `bson:"by,omitempty" json:"-"`
}

// ID names the reason in Task.HeldPassed. A task goes by its id: its key
// changes when it moves to another project.
func (r *HeldReason) ID() string {
	if r.Kind == HeldTask {
		return r.Kind + ":" + r.TaskID.Hex()
	}
	return r.Kind + ":" + r.Ref
}

// Words is the reason after "waits for".
func (r *HeldReason) Words() string {
	s := r.Text
	switch r.Kind {
	case HeldQuestion:
		return "the owner's answer to " + r.Ref
	case HeldDeploy:
		s = "the deploy of " + r.Ref[:min(len(r.Ref), 8)]
	case HeldTask:
		s = r.Ref
	case HeldDecision:
		s = r.decisionWords()
	}
	if r.Kind != HeldOther && r.Kind != HeldWindow && r.Kind != HeldDecision && r.Text != "" {
		s += " (" + r.Text + ")"
	}
	if r.Until != nil {
		s += ", until " + r.Until.UTC().Format("2006-01-02 15:04 UTC")
	}
	return s
}

// HeldChange is one line of Task.HeldLog.
type HeldChange struct {
	At time.Time `bson:"at"     json:"at"`
	By string    `bson:"by"     json:"by"`
	// ByID is the person who did it, empty for an agent, the system and older entries; it only
	// names them to other readers.
	ByID   string `bson:"byID,omitempty" json:"byID,omitempty"`
	Lifted bool   `bson:"lifted,omitempty" json:"lifted,omitempty"`
	// Ended: what the task waited for is there. Nobody lifted the hold.
	Ended bool `bson:"ended,omitempty" json:"ended,omitempty"`
	// Text is the reason, or for a lift why the task no longer waits.
	Text string `bson:"text,omitempty" json:"text,omitempty"`
}

// MaxHeldLog bounds Task.HeldLog, newest kept.
const MaxHeldLog = 50

// LogHold adds a line to HeldLog.
func (t *Task) LogHold(c HeldChange) {
	t.HeldLog = append(t.HeldLog, c)
	if n := len(t.HeldLog); n > MaxHeldLog {
		t.HeldLog = t.HeldLog[n-MaxHeldLog:]
	}
}

// CanBeHeld: a closed task waits for nothing, a someday one for a decision.
func (t *Task) CanBeHeld() bool { return !IsClosed(t.Status) && !IsParked(t.Status) }

// Passed reports whether somebody lifted the hold although r still stands.
func (t *Task) Passed(r *HeldReason) bool { return slices.Contains(t.HeldPassed, r.ID()) }

// HeldReasons are the reasons that the task's own fields show. openKey gives
// the key of a task that is still open, "" for any other. A deploy put on by
// hand is among them: only the delivery records know whether it is live. So is a
// decision in a comment: only the comments know whether it is answered.
func (t *Task) HeldReasons(openKey func(bson.ObjectID) string, now time.Time) []HeldReason {
	if !t.CanBeHeld() {
		return nil
	}
	var out []HeldReason
	add := func(r *HeldReason) {
		if !t.Passed(r) && !slices.ContainsFunc(out, func(o HeldReason) bool { return o.ID() == r.ID() }) {
			out = append(out, *r)
		}
	}
	if h := t.HeldBy; h != nil && h.stands(openKey, now) && !t.questionAnswered(h) {
		r := *h
		if r.Kind == HeldTask {
			r.Ref = openKey(r.TaskID) // it may have moved to another project
		}
		out = append(out, r)
	}
	for i := range t.Questions {
		if q := &t.Questions[i]; q.WaitsForOwner() && !q.IsSplitProposal() && !t.MergeOvertaken(q) {
			add(&HeldReason{Kind: HeldQuestion, Ref: q.ID})
		}
	}
	for _, id := range t.DependsOn {
		if key := openKey(id); key != "" {
			add(&HeldReason{Kind: HeldTask, Ref: key, TaskID: id})
		}
	}
	return out
}

// questionAnswered: r was put on by hand for a question that has its answer.
func (t *Task) questionAnswered(r *HeldReason) bool {
	_, comment := r.DecisionComment()
	return r.Kind == HeldDecision && !comment && !t.QuestionOpen(r.Ref)
}

// stands reports whether a reason put on by hand still holds.
func (r *HeldReason) stands(openKey func(bson.ObjectID) string, now time.Time) bool {
	if r.Kind == HeldTask {
		return openKey(r.TaskID) != ""
	}
	return r.Until == nil || r.Until.After(now)
}
