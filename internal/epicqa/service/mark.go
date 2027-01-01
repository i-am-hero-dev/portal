package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
)

// Marks marks the epic of a found round while a finding blocks it. The hub does it after it
// stored the result; the filing does what the round still owes. All fields are required.
type Marks struct {
	Gate tasksvc.EpicGate
	// Round reads the round as stored: the hub's copy has no records yet.
	Round func(ctx context.Context, id bson.ObjectID) (*model.Round, error)
	// Changed is Results.ChangedForFiling: the findings of a replaced round are not filed.
	Changed func(ctx context.Context, r *model.Round) (string, error)
	// Write is the task service's MarkQARound.
	Write func(ctx context.Context, epicID, roundID bson.ObjectID, judge tasksvc.QAJudge) error
	// Done records that the round owes no mark any more.
	Done func(ctx context.Context, roundID bson.ObjectID) error
}

// Mark marks the epic of the round if something blocks it now: a finding whose task was
// cancelled or deleted, or a gap that the owner answered, opens no epic. owed: the epic is
// not as the round saw it while records wait, so the round looks again before it writes one.
func (m *Marks) Mark(ctx context.Context, r *model.Round) (owed bool, err error) {
	if r, err = m.Round(ctx, r.ID); err != nil {
		return true, fmt.Errorf("read the QA round to mark: %w", err)
	}
	err = m.Write(ctx, r.EpicID, r.ID, func(ctx context.Context, epic *taskmodel.Task) (bool, error) {
		why, err := m.Changed(ctx, r) // a later read than epic: then the write is refused
		if owed = why != "" && len(r.Pending()) > 0; err != nil || why != "" {
			return false, err
		}
		blockers, err := m.Gate.Blockers(ctx, epic)
		return len(blockers) > 0, err
	})
	if err != nil && !errors.Is(err, task.ErrTaskNotFound) { // a deleted epic owes nothing
		return true, err
	}
	if owed && err == nil {
		return true, nil
	}
	return false, m.Done(ctx, r.ID)
}
