// Package filing turns the accepted findings of an epic QA round into tasks and owner
// questions, each once, also after a crash. Every round keeps one record per finding
// (model.Filing), born pending with the round's end; only the Filer moves it, once.
package filing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// Batch is how many findings one step writes before it asks again whether the epic changed.
const Batch = 10

// Reasons of a cancelled record: its destination can never be written.
const (
	ReasonEpicDeleted   = "the epic is deleted"
	ReasonQuestionsFull = "the epic holds the most questions it can"
	// ReasonProjectDeleted: the task was written while its project was deleted, and taken
	// back at once.
	ReasonProjectDeleted = "the project is deleted"
)

// Rounds reads a round and moves its records.
type Rounds interface {
	ByID(ctx context.Context, id bson.ObjectID) (*model.Round, error)
	Settle(ctx context.Context, roundID bson.ObjectID, key string, f *model.Filing, at time.Time) (bool, error)
	Tried(ctx context.Context, roundID bson.ObjectID, at time.Time) error
	Owe(ctx context.Context, roundID bson.ObjectID, key string, taskID bson.ObjectID) (bool, error)
	Ack(ctx context.Context, roundID bson.ObjectID, key, effect string) (bool, error)
	Delivered(ctx context.Context, roundID bson.ObjectID, key string) error
}

// Tasks writes and finds the destinations.
type Tasks interface {
	// Create is the task service's: it numbers the task and sends its events.
	Create(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error)
	FindByFinding(ctx context.Context, key string) (*taskmodel.Task, error)
	FindByIDWithDeleted(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	AddGapQuestion(ctx context.Context, epicID bson.ObjectID, prevSeq int, q *taskmodel.Question) (bool, error)
	// ReopenForQA is the task service's, see there.
	ReopenForQA(ctx context.Context, id, round bson.ObjectID, moves int) (*taskmodel.Task, error)
	// AuditQAReopen, PublishQAReopen and NotifyQAReopen are the task service's, see there.
	AuditQAReopen(ctx context.Context, t *taskmodel.Task)
	PublishQAReopen(ctx context.Context, t *taskmodel.Task) error
	NotifyQAReopen(ctx context.Context, t *taskmodel.Task)
	// ReopenDoneParent is the task service's, see there.
	ReopenDoneParent(ctx context.Context, child *taskmodel.Task) error
}

// Comments writes the comment of a reopen.
type Comments interface {
	// CreateWithID refuses an id that is there with task.ErrCommentExists.
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// Filer files the findings of rounds. All fields are required but Log.
type Filer struct {
	Rounds   Rounds
	Tasks    Tasks
	Comments Comments
	// Changed says why the epic is not as the round saw it, "" when it is
	// (service.Results.ChangedForFiling).
	Changed func(ctx context.Context, r *model.Round) (string, error)
	// BaseURL is the address of the hub, for the link from an idea to its epic.
	BaseURL string
	Now     func() time.Time
	Log     *zap.Logger
	// Mark looks whether the epic of a found round is to be marked (service.Marks.Mark).
	Mark func(ctx context.Context, r *model.Round) (owed bool, err error)
	// EffectLimit bounds one effect of a reopen; 0 is effectLimit.
	EffectLimit time.Duration
}

// Step is what a step left.
type Step struct {
	Pending int    // records that still wait
	Changed string // why the epic is not as the round saw it; nothing more is written then
}

// Link files every pending record whose destination exists, and cancels those whose
// destination can never be written. It runs first in every run, also when the epic
// changed: this is the way back after a crash between a write and its record. It also
// delivers what reopens still owe. A record that fails here does not stop the others.
func (f *Filer) Link(ctx context.Context, roundID bson.ObjectID) (Step, error) {
	ctx = asSystem(ctx)
	r, err := f.Rounds.ByID(ctx, roundID)
	if err != nil {
		return Step{}, err
	}
	// First: what comes after may use all the time of the step.
	early := f.deliverOwed(ctx, r, nil)
	if err = f.Rounds.Tried(ctx, roundID, f.Now()); err != nil {
		return Step{}, err
	}
	// Before any record is settled: the hub may have stopped before it marked the epic.
	if r.MarkOwed {
		owed, err := f.Mark(ctx, r)
		if err != nil {
			return Step{}, err
		}
		if owed { // Write marks first, or cancels
			return f.left(ctx, roundID, nil, early)
		}
	}
	epic, err := f.Tasks.FindByIDWithDeleted(ctx, r.EpicID)
	if err != nil {
		return Step{}, fmt.Errorf("read the epic: %w", err)
	}
	if err := f.reconcile(ctx, r, epic, ""); err != nil {
		logctx.L(ctx, f.log()).Warn("epic QA: a finding was not linked, it is tried again", zap.String("round", roundID.Hex()), zap.Error(err))
	}
	return f.left(ctx, roundID, nil, early)
}

// cancel ends the filing of a round whose build or contract was replaced: what exists is
// linked, the rest is cancelled. A record whose look fails stays pending.
func (f *Filer) cancel(ctx context.Context, r *model.Round, why string, early map[string]bool) (Step, error) {
	epic, err := f.Tasks.FindByIDWithDeleted(ctx, r.EpicID)
	if err != nil { // what reopens of this step owe is delivered all the same
		return f.left(ctx, r.ID, fmt.Errorf("read the epic: %w", err), early)
	}
	step, err := f.left(ctx, r.ID, f.reconcile(ctx, r, epic, why), early)
	step.Changed = why
	return step, err
}

// reconcile files every record whose destination exists before it cancels any other, so a
// stop in between leaves nothing written unlinked. why cancels what has no destination;
// "" cancels only what can never get one.
func (f *Filer) reconcile(ctx context.Context, r *model.Round, epic *taskmodel.Task, why string) error {
	// The looks run side by side, each bounded: hanging ones cost the step one limit in all.
	pending := r.Pending()
	linked, errs := make([]bool, len(pending)), make([]error, len(pending))
	var wg sync.WaitGroup
	for i, rec := range pending {
		wg.Go(func() {
			one, done := context.WithTimeout(ctx, f.limit())
			defer done()
			linked[i], errs[i] = f.link(one, r, epic, rec)
		})
	}
	wg.Wait()
	var missing []model.Filing
	for i, rec := range pending {
		if errs[i] == nil && !linked[i] {
			missing = append(missing, rec)
		}
	}
	for _, rec := range missing {
		reason := never(epic, rec.Kind)
		if reason == "" {
			reason = why
		}
		if reason != "" {
			one, done := context.WithTimeout(ctx, f.limit()) // a stalled one holds no other
			errs = append(errs, f.settle(one, r, rec.Key, &model.Filing{State: model.FilingCancelled, Reason: reason}))
			done()
		}
	}
	return errors.Join(errs...)
}

// link files the record when its destination exists and no reopen is due, and says whether
// it did.
func (f *Filer) link(ctx context.Context, r *model.Round, epic *taskmodel.Task, rec model.Filing) (bool, error) {
	if rec.Kind == model.KindGap {
		if q := gapQuestion(epic, rec.Key); q != "" {
			return true, f.settle(ctx, r, rec.Key, &model.Filing{State: model.FilingFiled, EpicID: &epic.ID, QuestionID: q})
		}
		return false, nil
	}
	t, err := f.Tasks.FindByFinding(ctx, rec.Key)
	if errors.Is(err, task.ErrTaskNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, due := reopenDue(r, t, rec); due {
		return false, nil
	}
	return true, f.filed(ctx, r, t, rec)
}

// never says why a record without its destination can never get one, "" when it can.
func never(epic *taskmodel.Task, kind string) string {
	switch {
	case epic.DeletedAt != nil:
		return ReasonEpicDeleted
	case kind == model.KindGap && len(epic.Questions) >= taskmodel.MaxQuestions:
		return ReasonQuestionsFull
	}
	return ""
}

func gapQuestion(epic *taskmodel.Task, key string) string {
	for i := range epic.Questions {
		if epic.Questions[i].Gap == key {
			return epic.Questions[i].ID
		}
	}
	return ""
}

func (f *Filer) settle(ctx context.Context, r *model.Round, key string, rec *model.Filing) error {
	_, err := f.Rounds.Settle(ctx, r.ID, key, rec, f.Now())
	return err
}

// left delivers what reopens of this step owe, also when a record failed, and reads what still waits.
// err, of the records before, comes back: the step is tried again then.
func (f *Filer) left(ctx context.Context, roundID bson.ObjectID, err error, early map[string]bool) (Step, error) {
	r, rerr := f.Rounds.ByID(ctx, roundID)
	if rerr == nil {
		f.deliverOwed(ctx, r, early)
	}
	if err != nil {
		logctx.L(ctx, f.log()).Warn("epic QA: a finding was not filed, it is tried again", zap.String("round", roundID.Hex()), zap.Error(err))
		return Step{}, err
	}
	if rerr != nil {
		return Step{}, rerr
	}
	// No record waits any more: the debt ends now, whatever became of the epic.
	if r.MarkOwed && len(r.Pending()) == 0 {
		if _, err := f.Mark(ctx, r); err != nil {
			return Step{}, err
		}
	}
	return Step{Pending: len(r.Pending())}, nil
}

func (f *Filer) log() *zap.Logger {
	if f.Log == nil {
		return zap.NewNop()
	}
	return f.Log
}
