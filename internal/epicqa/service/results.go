// Package service starts the QA rounds of an epic and takes their results.
package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// EpicTasks reads the epic and its subtasks.
type EpicTasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	FindByParentID(ctx context.Context, parentID bson.ObjectID) ([]*taskmodel.Task, error)
}

// EpicComments reads the comments of the epic.
type EpicComments interface {
	// FindByTaskID returns them the oldest first.
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
}

// Epics reads what a contract is made of.
type Epics struct {
	Tasks    EpicTasks
	Comments EpicComments
}

// read returns the epic with its subtasks and its contract as they are now.
func (e *Epics) read(ctx context.Context, id bson.ObjectID) (epic *taskmodel.Task, subs []*taskmodel.Task, c model.Contract, err error) {
	if epic, err = e.Tasks.FindByID(ctx, id); err != nil {
		return nil, nil, c, fmt.Errorf("load the epic: %w", err)
	}
	if subs, err = e.Tasks.FindByParentID(ctx, id); err != nil {
		return nil, nil, c, fmt.Errorf("list the subtasks of the epic: %w", err)
	}
	comments, err := e.Comments.FindByTaskID(ctx, id)
	if err != nil {
		return nil, nil, c, fmt.Errorf("load the comments of the epic: %w", err)
	}
	return epic, subs, model.Freeze(epic, comments, subs), nil
}

// Merged reads what came to the default branches with the tasks.
type Merged interface {
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]deliverymodel.Delivery, error)
}

// lastLanded is the commit of the tasks that came to the default branch of repo last, ""
// when none did.
func lastLanded(ctx context.Context, m Merged, tasks []*taskmodel.Task, repo string) (string, error) {
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	recs, err := m.ByTasks(ctx, ids)
	if err != nil {
		return "", fmt.Errorf("load the merges of the epic: %w", err)
	}
	return deliverymodel.LastLanded(recs, repo), nil
}

// Results takes what the walkers post. It runs in the hub. All fields are required.
type Results struct {
	Epics  Epics
	Store  epicqa.Storage
	Merged Merged
	Now    func() time.Time
	// File starts the filing of a round's findings; nil: nothing starts it here, and the
	// scan of the waiter finds the records. Its error is logged, never answered.
	File func(ctx context.Context, tenantID string, roundID bson.ObjectID) error
	// Mark is Marks.Mark; nil: the filing does it. Its error is logged, never answered.
	Mark func(ctx context.Context, r *model.Round) error
	Log  *zap.Logger
}

// Stale says why the round is not about the epic as it is now, "" when it is: the contract
// or a subtask changed, or a newer commit of the epic landed. The commits are read last: a
// merge that is stored after that comes too late for this round. Whoever acts on a finding
// asks again: the epic can change after the round.
func (s *Results) Stale(ctx context.Context, r *model.Round) (why string, err error) {
	epic, subs, now, err := s.Epics.read(ctx, r.EpicID)
	if err != nil {
		return "", err
	}
	if !now.Same(&r.Contract) {
		return "the contract of the epic or one of its subtasks changed during the round", nil
	}
	last, err := lastLanded(ctx, s.Merged, append([]*taskmodel.Task{epic}, model.Counted(subs)...), r.Repo)
	if err != nil || last == "" || last == r.SHA {
		return "", err
	}
	return "a newer commit of the epic, " + last + ", landed during the round, which is about " + r.SHA, nil
}

// Finish ends the round of the run with its result. A result with a fault changes
// nothing, so that the walker can put it right. A stale one ends the round and nothing of
// it is kept. The same result once more, after a lost answer, is accepted.
func (s *Results) Finish(ctx context.Context, runID bson.ObjectID, res *model.Result) error {
	r, err := s.Store.ByRun(ctx, runID)
	if err != nil {
		return err
	}
	if r.State != model.StateWalking {
		return over(r, res)
	}
	end, bad := r.Accept(res)
	if bad != nil || end.State != model.StateNotRun && end.State != model.StateStale {
		why, serr := s.Stale(ctx, r)
		if serr != nil {
			return serr
		}
		if why != "" {
			end, bad = &model.End{State: model.StateStale, Reason: why}, nil
		}
	}
	if bad != nil {
		return errx.Validation(bad.Error())
	}
	if end.State == model.StateFound {
		if end.Carried, err = s.toFile(ctx, r.EpicID, end.Carried); err != nil {
			return err
		}
	}
	ended, err := s.Store.End(ctx, r.ID, end, s.Now())
	if err != nil {
		return err
	}
	if !ended {
		if r, err = s.Store.ByRun(ctx, runID); err != nil {
			return err
		}
		return over(r, res)
	}
	if end.State == model.StateStale {
		return epicqa.Stale(end.Reason)
	}
	if end.State == model.StateFound {
		s.markEpic(ctx, r)
	}
	// A found round may have no record to file and still owe the mark.
	if len(end.Filings()) > 0 || end.State == model.StateFound {
		s.startFiling(ctx, r)
	}
	return nil
}

// markEpic opens a done epic again right away: the records are stored already, and a mark
// that is not written here is written by the filing.
func (s *Results) markEpic(ctx context.Context, r *model.Round) {
	if s.Mark == nil {
		return
	}
	ctx, cancel := context.WithTimeout(answerby.With(context.WithoutCancel(ctx)), markTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Mark(ctx, r) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done(): // also what does not end with it, as settling a write with a lost answer
		err = ctx.Err()
	}
	if err != nil && s.Log != nil {
		logctx.L(ctx, s.Log).Warn("epic QA: the epic was not marked, the filing marks it", zap.String("round", r.ID.Hex()), zap.Error(err))
	}
}

// markTimeout bounds how long the walker's answer waits for the mark.
var markTimeout = 10 * time.Second

// startFiling asks for the filing without the walker's answer waiting for it or failing
// with it: the records are stored already, and a lost start is made up for by the scan.
func (s *Results) startFiling(ctx context.Context, r *model.Round) {
	if s.File == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, fileStartTimeout)
		defer cancel()
		if err := s.File(ctx, r.TenantID, r.ID); err != nil && s.Log != nil {
			logctx.L(ctx, s.Log).Warn("epic QA: the filing did not start, the scan starts it", zap.String("round", r.ID.Hex()), zap.Error(err))
		}
	}()
}

// fileStartTimeout bounds the start of a filing when Temporal does not answer.
const fileStartTimeout = 10 * time.Second

// over answers a result for a round that has ended: nil when it was this result.
func over(r *model.Round, res *model.Result) error {
	switch {
	case r.State == model.StateStale:
		return epicqa.Stale(r.Reason)
	case r.Took(res):
		return nil
	}
	return epicqa.ErrOver
}
