package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/sessionrelay"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// readerLook is how often a reader is looked for while a task waits for one.
const readerLook = 5 * time.Minute

// Kinds of readers.
const (
	readerHosted = "hosted" // a session on a computer of the owner
	readerOpen   = "open"   // a free Codex session listed for reviews that works in the project
)

// ReaderWaits are the tasks whose text nobody could read. It is named so that the tests
// have a mock of it.
type ReaderWaits interface {
	NoReader(ctx context.Context, projectID bson.ObjectID) ([]taskmodel.Task, error)
	SawReaders(ctx context.Context, t *taskmodel.Task, kinds []string, at time.Time) error
}

// Readers finds out whether somebody can read the text of a task that waits for it.
type Readers struct {
	Waits ReaderWaits
	// MayRead says why no hosted session of the person in ctx can, nil when one can. The
	// budget of the reviews is not its question: State has that.
	MayRead func(ctx context.Context, t *taskmodel.Task) error
	// Again starts the readings of texts that were sent back and changed since, and says
	// when the next one is due. nil = nobody does.
	Again func(ctx context.Context, projectID bson.ObjectID) (next time.Time, err error)
}

// textsToRead has the texts read that wait for it, and returns when to look again, zero for none.
func (s *Service) textsToRead(ctx context.Context, st *orchestrator.State, now time.Time) time.Time {
	again := s.readAgain(ctx, st.Settings, now)
	if s.lookForReaders(ctx, st, now) {
		again = sooner(again, now.Add(readerLook))
	}
	return again
}

// readAgain has the changed texts read. It keeps no run from starting: what could not be
// done now is done at the next look, whose time it returns, zero for none.
func (s *Service) readAgain(ctx context.Context, set *model.Settings, now time.Time) time.Time {
	if s.cfg.Readers == nil || s.cfg.Readers.Again == nil || !set.On || set.Paused {
		return time.Time{}
	}
	next, err := s.cfg.Readers.Again(actor.WithOwner(ctx, set.OwnerID), set.ProjectID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: a changed text is read again later", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		return sooner(next, now.Add(handRetry))
	}
	return next
}

// lookForReaders notes which readers are there for the tasks whose text nobody could
// read, and reports whether there are such tasks. A kind that was not there at the
// last look becomes an event, so one that stays wakes the orchestrator once.
func (s *Service) lookForReaders(ctx context.Context, st *orchestrator.State, now time.Time) bool {
	set := st.Settings
	if s.cfg.Readers == nil || !set.On || set.Paused {
		return false
	}
	waits, err := s.noteReaders(ctx, st, now)
	if err != nil { // the look itself goes on
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: who can read a task is looked up again later", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		return true
	}
	return waits
}

func (s *Service) noteReaders(ctx context.Context, st *orchestrator.State, now time.Time) (bool, error) {
	set, budget := st.Settings, st.ReviewBudget()
	tasks, err := s.cfg.Readers.Waits.NoReader(ctx, set.ProjectID)
	if err != nil || len(tasks) == 0 {
		return false, err
	}
	owner := actor.WithOwner(ctx, set.OwnerID)
	open, err := s.openReaders(owner, set, now)
	if err != nil {
		return true, err
	}
	for i := range tasks {
		t := &tasks[i]
		kinds := []string{}
		if hosted, herr := s.mayRead(owner, t); herr != nil {
			return true, herr
		} else if hosted && (budget == nil || !budget.Used()) {
			kinds = append(kinds, readerHosted)
		}
		if open {
			kinds = append(kinds, readerOpen)
		}
		if err = s.cfg.Readers.Waits.SawReaders(ctx, t, kinds, now); err != nil {
			return true, err
		}
	}
	return true, nil
}

// openReaders reports whether an open session could be asked now. One that start_review
// would refuse, as it works in another project, is no reader: counted as one, it would
// hide the first that is.
func (s *Service) openReaders(ctx context.Context, set *model.Settings, now time.Time) (bool, error) {
	listed, err := s.reviewers(ctx, set)
	if err != nil {
		return false, err
	}
	listed = slices.DeleteFunc(slices.Clone(listed), func(id string) bool { return !strings.HasPrefix(id, sessionrelay.CodexPrefix) })
	if len(listed) == 0 || s.cfg.HandOuts == nil {
		return false, nil
	}
	able, err := s.cfg.HandOuts.AbleReviewers(ctx, set.ProjectID, listed)
	if err != nil || len(able) == 0 {
		return false, err
	}
	free, err := s.cfg.Events.Free(ctx, able, now)
	return len(free) > 0, err
}

// mayRead tells a refusal from a failure.
func (s *Service) mayRead(ctx context.Context, t *taskmodel.Task) (bool, error) {
	err := s.cfg.Readers.MayRead(ctx, t)
	var refused *errx.Error
	if errors.As(err, &refused) && refused.Kind() != errx.KindInternal {
		return false, nil
	}
	return err == nil, err
}
