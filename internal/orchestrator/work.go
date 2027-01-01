package orchestrator

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// HandOutActor is the actor id of what the hand-out writes: no agent or person has it.
const HandOutActor = taskmodel.HandOutActor

// Step is how close the work of a task is to a release: the lower goes first.
type Step int

// The steps, in the order of the hand-out.
const (
	// StepApproved: its open pull request has an ok of its head, also one the merge sent back with that head.
	StepApproved Step = iota + 1
	// StepOpenPR: a standing back and an open pull request, also when an earlier head had an ok.
	StepOpenPR
	// StepBack is a back without an open pull request.
	StepBack
	// StepText is a text that was sent back.
	StepText
	// StepStart is a task to start; the limit of open pull requests holds only these.
	StepStart
)

// ErrHeld: the assignment stays and its message is not sent now. HandOut.After says it.
var ErrHeld = errors.New("the message of the assignment waits")

// WorkEvents are the reads of the hand-out of work that nobody has (part of Events).
type WorkEvents interface {
	// Startable returns the tasks of Nobody without any task whose newest verdict is a back,
	// also one whose author is not known: backs go out by their own rules. In order.
	Startable(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]taskmodel.Task, error)
	// UnsentWork returns the work that the hand-out assigned and whose message was not
	// stored, while the assignment holds and nobody claimed the task; Send checks the rest.
	UnsentWork(ctx context.Context, projectID bson.ObjectID, at time.Time) ([]UnheldBack, error)
	// Steps returns StepApproved, StepOpenPR or StepText for those of the tasks that are at one.
	Steps(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]Step, error)
	// OpenPulls counts the open pull requests of the project, each repo and number once.
	OpenPulls(ctx context.Context, projectID bson.ObjectID) (int, error)
	// FreeBut is Free with the assignment of that task left out.
	FreeBut(ctx context.Context, sessions []string, taskID bson.ObjectID, at time.Time) ([]string, error)
	// Paused returns those of the sessions that get no work: they gave handed-out work back.
	Paused(ctx context.Context, sessions []string, at time.Time) ([]string, error)
	// Subtree returns the ids of the task with that key and of its subtasks at any depth.
	Subtree(ctx context.Context, projectID bson.ObjectID, key string) (map[bson.ObjectID]bool, error)
	// InSubtree reports whether Subtree of the key would hold the task now.
	InSubtree(ctx context.Context, projectID bson.ObjectID, key string, taskID bson.ObjectID) (bool, error)
	// ReadyNow reports whether the task, as read, could be started now by whoever holds
	// it: a next action that waits for nothing.
	ReadyNow(ctx context.Context, t *taskmodel.Task, at time.Time) (bool, error)
	// ReserveSession takes the session for the look named by look until then, false when
	// another look holds it. The same look may take it again.
	ReserveSession(ctx context.Context, sessionID string, look bson.ObjectID, until, at time.Time) (bool, error)
	// EndLook gives back those of the sessions that the look still keeps: what it handed out
	// is stored by now, and Free sees that.
	EndLook(ctx context.Context, sessions []string, look bson.ObjectID) error
	// CriticalOpen returns a step of a critical task that has nobody now: to start, a
	// back, a review or the closing; nil without one. Then no task of a lower priority is handed out.
	// mayStart is HandOuts.MayStart: a task it refuses, such as one whose text waits for its
	// reader, has nothing for a session.
	CriticalOpen(ctx context.Context, projectID bson.ObjectID, at time.Time, mayStart func(context.Context, *taskmodel.Task) error) (*CriticalStep, error)
}

// CriticalStep names a critical task and the step of it that has nobody.
type CriticalStep struct{ TaskKey, Step string }

// The steps of a CriticalStep, as a refusal says them.
const (
	CriticalToStart  = "nobody has it and it can be started"
	CriticalBack     = "a review sent it back and nobody has it"
	CriticalSettle   = "the review of its text sent it back: no work on it starts, only assign_task can give a session the step to settle the text"
	CriticalUnread   = "nobody reviews it"
	CriticalUnclosed = "it has its ok and nobody closes it"
)
