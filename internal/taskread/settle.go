package taskread

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// ErrOwnReader refuses the session that let the text pass. Another one gets the task.
var ErrOwnReader = errx.Conflict("the session read the text of this task and let it pass, so another session does the work")

// ForSession is Check for a task that goes to an open session. A text that was sent back
// is no refusal there: the session gets the step to settle it, Pass.Settle, not the work.
func (s *Service) ForSession(ctx context.Context, t *model.Task, sessionID string) (Pass, error) {
	p, err := s.check(ctx, t, sessionID)
	if err == nil && p.Settle != nil && t.OpenQuestions() > 0 {
		return Pass{}, errx.Conflict(t.Key + " cannot be handed out: the review of its text sent it back, and settling that waits for the answer to its open question")
	}
	return p, err
}

// SettleText tells a session what to do with a text that was sent back.
func SettleText(t *model.Task, reading bson.ObjectID) string {
	return fmt.Sprintf(`Your step on %[1]s is its text, not the work: a reader sent the text back. Do not claim it, change no code.
Read get_task {"task_key":%[1]q,"comments":true}: the points are in its comment %[2]s ("Spec review").
Settle each one with update_task in the description or the scenarios. What should be split off becomes a task of its own (create_task). Decide what the code, the docs or a test can tell; ask_owner only what is the owner's, and then unassign_task; an answer goes into the description too.
Make all changes one right after the other: your step ends with the first one. After 2 minutes without a further change it is read again, and then handed out.
When you do not settle it, say why with comment_task and unassign_task it.`, t.Key, reading.Hex())
}

// still is how long a changed text has to be left alone before it is read again: the
// description and the scenarios are changed one after the other.
const still = 2 * time.Minute

// Hosted starts the session that reads.
type Hosted interface {
	Start(ctx context.Context, in *runner.CommitReviewStart) error
}

// ReadAgain starts a reading of each text of the project that was changed since a reader
// answered about it, or was asked to after a back. It says when the next one is due, zero
// for none. When a reading cannot start, the task keeps why, and the orchestrator is told once a reader is there.
func (s *Service) ReadAgain(ctx context.Context, projectID bson.ObjectID, h Hosted) (next time.Time, err error) {
	read, err := s.cfg.Readings.ReadBefore(ctx, projectID)
	if err != nil {
		return next, err
	}
	var errs []error
	for i := range read {
		t := &read[i]
		// A running reading ends first, and NoReader has a way of its own to the next one.
		if r := t.Reading; r.Hash == t.TextHash() || r.ActiveAt(utc.Now()) || r.Answer != nil || r.NoReader || t.WorkedOnBefore() || refused(t) != nil {
			continue
		}
		if due := t.UpdatedAt.Add(still); due.After(utc.Now()) {
			if next.IsZero() || due.Before(next) {
				next = due
			}
			continue
		}
		if err = s.readAgain(ctx, t, h); err != nil {
			errs = append(errs, fmt.Errorf("read %s again: %w", t.Key, err))
		}
	}
	return next, errors.Join(errs...)
}

func (s *Service) readAgain(ctx context.Context, t *model.Task, h Hosted) error {
	needs, err := s.needs(ctx, t)
	if err != nil || !needs {
		return err // its tier lets it go: nobody reads it
	}
	id, runID := bson.NewObjectID(), bson.NewObjectID()
	// Conditional on the text and the reading as they are in t: of two looks one starts it.
	if _, err = s.cfg.Readings.StartReading(ctx, t, id, runnermodel.CommitReviewer(runID), 0); err != nil {
		if saidNo(err) {
			return nil // it changed meanwhile, or another look was faster
		}
		return err
	}
	if err = h.Start(ctx, &runner.CommitReviewStart{RunID: runID, Task: t, Reading: id}); err != nil {
		return s.NotStarted(ctx, t, id, err)
	}
	return nil
}

// NotStarted ends a reading whose reader could not start and keeps why. A caller that hung
// up does not leave it running.
func (s *Service) NotStarted(ctx context.Context, t *model.Task, id bson.ObjectID, err error) error {
	why := "the session could not be asked now"
	if saidNo(err) {
		why = err.Error()
	}
	return s.Cancel(context.WithoutCancel(ctx), t, id, why, true)
}

// saidNo tells a refusal from a failure.
func saidNo(err error) bool {
	var no *errx.Error
	return errors.As(err, &no) && no.Kind() != errx.KindInternal
}
