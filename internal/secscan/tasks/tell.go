package tasks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// tellTime bounds one finding, so that a write that hangs does not stop the others.
const tellTime = 2 * time.Second

// TellStore is the part of the findings store that telling needs.
type TellStore interface {
	ToTell(ctx context.Context, limit int) ([]model.Finding, error)
	Told(ctx context.Context, id bson.ObjectID) error
	TellTried(ctx context.Context, id bson.ObjectID, at time.Time) error
}

// Notes writes a comment under a chosen id: task.ErrCommentExists when it is taken.
type Notes interface {
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// Said finds a comment by its id, a deleted one too.
type Said interface {
	Stored(ctx context.Context, id bson.ObjectID) (bool, error)
}

// Teller says once on the task of a finding how its hold ended. It says what is stored on
// the finding and asks nobody else.
type Teller struct {
	Store TellStore
	Tasks Finder
	Notes Notes
	Said  Said
	// Alive is an errx not-found for a project that is gone, deleted or never there.
	Alive func(ctx context.Context, projectID bson.ObjectID) error
	Log   *zap.Logger
}

// TellWaiting tells up to Batch findings. One that fails goes behind the others.
func (s *Teller) TellWaiting(ctx context.Context) (failed int, err error) {
	waiting, err := s.Store.ToTell(ctx, Batch)
	if err != nil {
		return 0, err
	}
	for i := range waiting {
		if err = ctx.Err(); err != nil {
			return failed, fmt.Errorf("tell the outcomes of findings: %w", err) // the rest was not tried
		}
		fd := &waiting[i]
		tctx := tenant.Set(ctx, fd.TenantID)
		if terr := s.tell(tctx, fd); terr != nil {
			failed++
			logctx.L(ctx, s.Log).Warn("security finding: its outcome was not told", zap.String("finding", fd.ID.Hex()), zap.Error(terr))
			if merr := s.tried(tctx, fd.ID); merr != nil {
				logctx.L(ctx, s.Log).Warn("security finding: mark tried", zap.String("finding", fd.ID.Hex()), zap.Error(merr))
			}
		}
	}
	return failed, nil
}

// tried marks the failure also when the time of the pass ended in it.
func (s *Teller) tried(ctx context.Context, id bson.ObjectID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.Store.TellTried(ctx, id, utc.Now())
}

// tell writes the comment under the finding's id, so that a repeat finds the first one.
func (s *Teller) tell(ctx context.Context, fd *model.Finding) error {
	ctx, cancel := context.WithTimeout(ctx, tellTime)
	defer cancel()
	ctx = actor.Set(ctx, actor.Actor{ID: creatorID, Type: actor.TypeSystem, Name: "iamhero"})
	t, err := s.taskFor(ctx, fd)
	if err != nil {
		return err
	}
	if t == nil { // nobody to tell, now or later
		return s.Store.Told(ctx, fd.ID)
	}
	_, err = s.Notes.CreateWithID(ctx, fd.ID, t.ID.Hex(), Outcome(fd), taskmodel.CommentSystem)
	if errors.Is(err, task.ErrCommentExists) {
		stored, serr := s.Said.Stored(ctx, fd.ID)
		if serr != nil {
			return fmt.Errorf("find the comment of %s: %w", t.Key, serr)
		}
		if stored {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("comment on %s: %w", t.Key, err)
	}
	return s.Store.Told(ctx, fd.ID)
}

// taskFor is the task to tell it on, nil when there is none: it is deleted, or the project is.
func (s *Teller) taskFor(ctx context.Context, fd *model.Finding) (*taskmodel.Task, error) {
	if fd.TaskKey == "" {
		return nil, nil //nolint:nilnil // no task is an answer
	}
	if err := s.Alive(ctx, fd.ProjectID); err != nil {
		if xe := (*errx.Error)(nil); errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
			return nil, nil //nolint:nilnil // no task is an answer
		}
		return nil, fmt.Errorf("find the project: %w", err)
	}
	t, err := s.Tasks.FindBySecFinding(ctx, fd.ProjectID, fd.ID)
	switch {
	case errors.Is(err, task.ErrTaskNotFound):
		return nil, nil //nolint:nilnil // no task is an answer
	case err != nil:
		return nil, fmt.Errorf("find the task: %w", err)
	case t.DeletedAt != nil:
		return nil, nil //nolint:nilnil // no task is an answer
	}
	return t, nil
}
