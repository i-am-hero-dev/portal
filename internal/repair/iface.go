// Package repair reserves an approved pull request in conflict for one hosted run that
// resolves the conflict, while its task stays in review. One document per pull request,
// its lane, decides by conditional writes: admission (one run at a time, two in a UTC day,
// across heads and tasks), the timeout of a run that no runner took, the hand-over to a
// session and recovery after a crash. The task carries the right of a run to start,
// which a claim or a hold takes away. It does not decide when auto-merge asks for a repair, nor write the prompt.
package repair

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Errors of Admit. ErrBusy: a run holds the task, or runs came and went under every try;
// ask again at the next tick, not only when a run ends. ErrRefused, ErrQuota: no run, and
// the guarded hand-over ran. ErrTaken: a session or a hold has the task, there
// is nothing to hand over. ErrEnded: the run of this head does not own the
// task (over, revoked); this look has nothing to do. Any other error is unsure: nothing
// was handed over and the sweep settles it.
var (
	ErrBusy    = errx.Conflict("a repair run holds the task")
	ErrQuota   = errx.Conflict("the pull request had its repair runs today")
	ErrTaken   = errx.Conflict("the task is not free for a repair run")
	ErrRefused = errx.Conflict("the budget gives no repair run")
	ErrEnded   = errx.Conflict("the repair run of this head does not own the task")
	// ErrRevoked: the run lost its right to start (claim, hold, requeue, timeout).
	ErrRevoked = errx.Conflict("the repair run may not start")
	// ErrNotRepair: a runner asked a repair start or end for a run that is no repair run
	// of its tenant. Nothing is written.
	ErrNotRepair = errx.Validation("not a repair run")
	// ErrNotFound: the pull request has no lane, or the run owns none.
	ErrNotFound = errx.NotFound("no repair lane")
)

// Lanes are the conditional writes of the lane of a pull request (package storage).
type Lanes interface {
	Get(ctx context.Context, tenantID, repo string, pr int) (*model.Lane, error)
	ByRun(ctx context.Context, tenantID string, runID bson.ObjectID) (*model.Lane, error)
	Reserve(ctx context.Context, l *model.Lane) (bool, error)
	Refuse(ctx context.Context, l *model.Lane) (bool, error)
	RefuseUsedUp(ctx context.Context, l *model.Lane) (bool, error)
	Move(ctx context.Context, l *model.Lane, from []string, phase string) (bool, error)
	Drop(ctx context.Context, l *model.Lane) (bool, error)
	TakeHandoff(ctx context.Context, l *model.Lane, now, until time.Time) (bool, error)
	Finish(ctx context.Context, l *model.Lane, look string) (bool, error)
	Looked(ctx context.Context, l *model.Lane) error
	Unsettled(ctx context.Context) ([]model.Lane, error)
	OwnedForTask(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error)
}

// Tasks are the reads of a task and the rights of a run on it (task model Repair).
type Tasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	GrantRepair(ctx context.Context, taskID, runID bson.ObjectID, now time.Time) (bool, error)
	StartRepair(ctx context.Context, taskID, runID bson.ObjectID, now time.Time) (bool, error)
	HandOffRepair(ctx context.Context, taskID bson.ObjectID, h taskmodel.RepairHandoff) (bool, error)
	DecideRepair(ctx context.Context, taskID bson.ObjectID, h taskmodel.RepairHandoff) (bool, error)
}

// Runs are the runner runs, by id.
type Runs interface {
	Get(ctx context.Context, tenantID string, id bson.ObjectID) (*runmodel.Run, error)
	Create(ctx context.Context, r *runmodel.Run) error
	SetIfQueued(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error)
	AuthorizeExec(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, epoch int64, at time.Time) (bool, error)
	EndRepair(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, epoch int64, result, reason string, at time.Time) (bool, error)
}

// Budget says whether the project may spend on another run now (orchestrator MayRun).
type Budget interface {
	MayRun(ctx context.Context, projectID bson.ObjectID) error
}

// Own registers a run as the project's work, so the orchestrator's day counts its cost
// (orchestrator_runs, an upsert by run id: a replay registers it once).
type Own interface {
	AddRun(ctx context.Context, r *orchmodel.Run) error
	DropRun(ctx context.Context, runID bson.ObjectID) error
}

// PR names the pull request of a repair and the head that was judged.
type PR struct {
	TenantID string
	Repo     string
	Number   int
	Head     string
	TaskID   bson.ObjectID
	// Handoff is set for SendBack: the hand-over that asks for it.
	Handoff taskmodel.RepairHandoff
}

// Now is what the pull request is at the moment of a hand-over, read anew.
type Now struct {
	Head     string
	Conflict bool
	// Approved: an ok that counts is on Head.
	Approved bool
}

// PullRequests are the reads and moves of the guarded hand-over; auto-merge supplies them.
// SendBack is its own conditional move (it reads again in the move) and safe twice. Its
// write of the task holds only while repair.handoff of the task is pr.Handoff: a
// hand-over that lost its lease must not take the task from a later run. Look
// judges a pull request anew at the head it has now; it must be safe to run twice and at
// the same time (the hand-over and the sweep may both judge a waiting head), as a judgement
// of a head is. The end of a run asks for a look only at a head that is newer than its own,
// so a look that got repair.ErrBusy is asked again by its caller's tick.
type PullRequests interface {
	// Current of a pull request that is closed, gone or out of reach for good is an answer
	// with Conflict false. An error means "try again": the hand-over keeps the task, and its
	// other pull requests wait.
	Current(ctx context.Context, pr PR) (*Now, error)
	SendBack(ctx context.Context, pr PR, why error) error
	Look(ctx context.Context, pr PR) error
}
