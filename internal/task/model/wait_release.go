package model

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MaxParkedWait is how long the claim of an urgent task may only wait while its holder
// works on another task.
const MaxParkedWait = 15 * time.Minute

// IsUrgent reports whether a task of this priority may not stay with a holder that works on
// another one.
func IsUrgent(priority string) bool { return priority == PriorityCritical || priority == PriorityHigh }

// WaitRelease is a claim that iamhero released because it only waited while its holder
// worked on another task. It is on the task from the release until everything that
// follows it is done, so whoever goes on after a failure needs nothing else.
type WaitRelease struct {
	// ID is also the id of the comment, so that is written once.
	ID bson.ObjectID `bson:"id"`
	// For and Since are the wait as the holder said it.
	For   string    `bson:"for"`
	Since time.Time `bson:"since"`
	// Holder is the name to show. HolderID and OwnerID are the holder as in Claim.
	Holder   string `bson:"holder"`
	HolderID string `bson:"holderID"`
	OwnerID  string `bson:"ownerID,omitempty"`
	// SessionID is the session of the holder that works on another task. It is told.
	SessionID string    `bson:"sessionID"`
	At        time.Time `bson:"at"`
}

// NewWaitRelease is for a claim that has a wait, held by the session. The storage sets At.
func NewWaitRelease(c *Claim, sessionID string) *WaitRelease {
	return &WaitRelease{ID: bson.NewObjectID(), For: c.Waits.For, Since: c.Waits.At, Holder: c.HolderName(), HolderID: c.ActorID, OwnerID: c.OwnerID, SessionID: sessionID}
}

// Notice is what the old holder of the task is told. It has the time: the holder may have claimed the
// task again before it reads this.
func (r *WaitRelease) Notice(key string) string {
	return fmt.Sprintf("your claim on %s was released at %s UTC: it only waited, and you work on another task. The task is free for others now: do not go on with it unless you claimed it again after that", key, r.At.UTC().Format("2006-01-02 15:04:05"))
}

// Comment is what the task says about it. Only a person or a model can tell from the
// words of the wait whether all of the task waits.
func (r *WaitRelease) Comment() string {
	return fmt.Sprintf("iamhero released the claim of %s and moved the task to todo: the claim only waited since %s UTC, and its holder works on another task now. It waited for:\n\n> %s\n\n"+
		"Whoever takes the task does the part that can go on. If another task blocks all of it, put it on hold for that task (`hold_kind: task` with `hold_ref`).",
		r.Holder, r.Since.UTC().Format("2006-01-02 15:04"), r.For)
}
