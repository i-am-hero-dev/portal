package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// SessionWindow bounds the number of lines on a stored session page. A message
// that came in pieces is one line.
const SessionWindow = 50

// SessionRunners reads the machines a session page speaks about.
type SessionRunners interface {
	FindByID(context.Context, bson.ObjectID) (*model.Runner, error)
	FindActive(context.Context) ([]*model.Runner, error)
}

// SessionViewStore reads what is stored of a session.
type SessionViewStore interface {
	SessionPage(context.Context, *model.Run, int, *int64) (model.SessionPage, error)
	SentCommands(context.Context, *model.Run) (sent []proto.SessionCommand, open bool, err error)
}

// SessionReader builds an authorized snapshot from hub storage.
type SessionReader struct {
	Runners SessionRunners
	Runs    runner.RunStorage
	Tasks   Tasks
	// Approvals adds the open tool requests; nil = none are shown.
	Approvals *SessionApprovals
	Store     SessionViewStore
}

// SessionSnapshot contains the saved events and runner status at read time.
type SessionSnapshot struct {
	Run *model.Run
	model.SessionPage
	Offline  bool
	LastSeen time.Time
	Cards    []ApprovalCard
	// Sent are the messages and retries people sent, oldest first.
	Sent []proto.SessionCommand
	// Starting: the runner has not opened the command list yet, so nothing
	// can be sent for a moment.
	Starting bool
	// TakeOver is nil for a run that is not taken over from this page.
	TakeOver *SessionTakeOver
}

// Read checks the tenant, the caller's task area and whose run it is before
// reading text: a session belongs to one person.
func (s SessionReader) Read(ctx context.Context, id string, after *int64) (*SessionSnapshot, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	run, err := s.Runs.Get(ctx, tenant.MustGet(ctx), oid)
	if err != nil {
		return nil, err
	}
	task, err := s.Tasks.GetByID(ctx, run.TaskID.Hex())
	if err != nil {
		return nil, err
	}
	if err = requireRunOwner(ctx, run); err != nil {
		return nil, err
	}
	run.TaskKey = task.Key
	page, err := s.Store.SessionPage(ctx, run, SessionWindow, after)
	if err != nil {
		return nil, err
	}
	if err = joinLines(run, &page); err != nil {
		return nil, err
	}
	snap := &SessionSnapshot{Run: run, SessionPage: page, Offline: run.State == model.RunOffline}
	if run.KeeperSession {
		var open bool
		if snap.Sent, open, err = s.Store.SentCommands(ctx, run); err != nil {
			return nil, err
		}
		snap.Starting = !open
	}
	if snap.TakeOver, err = s.takeOver(ctx, run, task); err != nil {
		return nil, err
	}
	if s.Approvals != nil {
		if snap.Cards, err = s.Approvals.Cards(ctx, run); err != nil {
			return nil, err
		}
	}
	if run.LastBeatAt != nil {
		snap.LastSeen = run.LastBeatAt.UTC()
	}
	if run.RunnerID == nil {
		return snap, nil
	}
	machine, err := s.Runners.FindByID(ctx, *run.RunnerID)
	if errors.Is(err, runner.ErrNotFound) {
		snap.Offline = true
		return snap, nil
	}
	if err != nil {
		return nil, err
	}
	snap.Offline = snap.Offline || !machine.Online(utc.Now())
	if machine.LastSeenAt != nil && machine.LastSeenAt.After(snap.LastSeen) {
		snap.LastSeen = machine.LastSeenAt.UTC()
	}
	return snap, nil
}
