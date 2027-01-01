package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// Seats gives a review of a commit the one place that a task has for a reviewer:
// the review in progress that start_review records too. So whoever asks first, the
// orchestrator or a hand-over, one reviewer reads a commit, and the other side takes
// the verdict of that one. A nil *Seats gives every review its place.
type Seats struct {
	Tasks    SeatTasks
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	Reviews interface {
		StartReview(ctx context.Context, taskID string, in *task.ReviewStartInput) (*taskmodel.ReviewHold, error)
		EndReview(ctx context.Context, taskID, reviewID string) error
	}
	Records SeatRecords
	// Target looks at GitHub before a reviewer starts; nil = every commit is there.
	Target Target
}

// SeatTasks reads the task that a review is about.
type SeatTasks interface {
	Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
}

// SeatRecords are the automatic reviews that may hold the seat.
type SeatRecords interface {
	ByTask
	// Take settles a record that still waits with the verdict of another review.
	Take(ctx context.Context, id bson.ObjectID, v *taskmodel.Review, at time.Time) (bool, error)
	// Drop makes a record that still waits stale.
	Drop(ctx context.Context, id bson.ObjectID) error
}

// takesSeat: a security review looks for something else, so it goes on beside another.
func (r *Record) takesSeat() bool { return r.Review != tasktier.ReviewSecurity }

// Free looks before a reviewer is chosen. Over = another review gave its verdict on
// the commit, and the record has it now, or the commit is not to be reviewed any more.
// Later = another review of the task goes on.
func (s *Seats) Free(ctx context.Context, r *Record) (Step, error) {
	free := Step{Outcome: Working}
	if s == nil {
		return free, nil
	}
	t, err := s.Tasks.Get(ctx, r.TaskID)
	if err != nil {
		return Step{}, fmt.Errorf("load task: %w", err)
	}
	if a := r.Last(); a != nil && a.Problem == "" && r.takesSeat() && r.sits(t, a) {
		return free, nil // its own reviewer is at it
	}
	// Each time, because the wait for the place or the budget can take a day.
	if s.Target != nil {
		there, terr := s.Target.There(ctx, t, r)
		if terr != nil {
			return Step{}, terr
		}
		if !there {
			return Step{Outcome: Over}, s.Records.Drop(ctx, r.ID)
		}
	}
	if !r.takesSeat() {
		return free, nil
	}
	said, err := s.Comments.FindByTaskID(ctx, r.TaskID)
	if err != nil {
		return Step{}, fmt.Errorf("load the verdicts: %w", err)
	}
	if v := taskmodel.StandingVerdict(said, r.SHA, r.Review == tasktier.ReviewCodex, !r.anyModel()); v != nil {
		if _, err = s.Records.Take(ctx, r.ID, v.Review, v.CreatedAt); err != nil {
			return Step{}, err
		}
		return Step{Outcome: Over}, nil
	}
	if !t.ReviewHold.ActiveAt(utc.Now()) {
		return free, nil
	}
	of, err := s.holder(ctx, r, t.ReviewHold.ID)
	if err != nil {
		return Step{}, err
	}
	if of != nil && of.stopping() { // two reviewers would be at work; its end frees the place
		return Step{Outcome: Later, Why: "the review of " + of.ShortSHA() + ", which a newer commit replaced, is being stopped"}, nil
	}
	if of != nil && (of.Stale || of.Last().Problem != "") {
		return free, s.end(ctx, r.TaskID, t.ReviewHold.ID)
	}
	return Step{Outcome: Later, Why: t.ReviewHold.Holder() + " reads " + t.ReviewHold.ShortSHA() + " of the task"}, nil
}

// sits: the attempt has the place. A Codex session that was asked keeps it until its
// attempt is over, also when the review in progress ran out. A Claude run that has to wait gives
// it back and takes it again.
func (r *Record) sits(t *taskmodel.Task, a *Attempt) bool {
	if t.ReviewHold.ActiveAt(utc.Now()) && t.ReviewHold.ID == a.RunID {
		return true
	}
	return r.Review == tasktier.ReviewCodex && t.StartedReviewSHA(a.RunID.Hex()) != ""
}

// holder is the automatic review that is the review in progress, nil when that is
// another one.
func (s *Seats) holder(ctx context.Context, r *Record, review bson.ObjectID) (*Record, error) {
	all, err := s.Records.ByTask(ctx, r.TaskID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if a := all[i].Last(); a != nil && a.RunID == review {
			return &all[i], nil
		}
	}
	return nil, nil
}

// Sit records the attempt as the review in progress, once. Later = another review
// was first.
func (s *Seats) Sit(ctx context.Context, r *Record, a *Attempt) (Step, error) {
	if s == nil || !r.takesSeat() {
		return Step{Outcome: Working}, nil
	}
	t, err := s.Tasks.Get(ctx, r.TaskID)
	if err != nil {
		return Step{}, fmt.Errorf("load task: %w", err)
	}
	if r.sits(t, a) {
		return Step{Outcome: Working}, nil
	}
	in := &task.ReviewStartInput{ID: a.RunID, SHA: r.SHA, Reviewer: "Claude", Model: a.Model, SessionID: a.Session, TTL: AttemptTime + 5*time.Minute, CommitOnly: r.ForRelease}
	if r.Review == tasktier.ReviewCodex {
		in.Reviewer, in.Model, in.TTL, in.ByCodex = "Codex", "", 0, true
		in.CodexNeeded = func(context.Context) (bool, time.Time, error) { return !r.anyModel(), time.Time{}, nil }
	}
	_, err = s.Reviews.StartReview(ctx, r.TaskID.Hex(), in)
	if errors.Is(err, task.ErrReviewInProgress) || errors.Is(err, task.ErrAlreadyReviewed) || errors.Is(err, task.ErrHandoffChanged) {
		return Step{Outcome: Later, Why: err.Error()}, nil
	}
	if err != nil {
		return Step{}, fmt.Errorf("record the review in progress: %w", err)
	}
	return Step{Outcome: Working}, nil
}

// Leave frees the place of the attempt, if it still has it.
func (s *Seats) Leave(ctx context.Context, r *Record, a *Attempt) error {
	if s == nil || a == nil || !r.takesSeat() {
		return nil
	}
	return s.end(ctx, r.TaskID, a.RunID)
}

func (s *Seats) end(ctx context.Context, taskID, review bson.ObjectID) error {
	err := s.Reviews.EndReview(ctx, taskID.Hex(), review.Hex())
	if err != nil && !errors.Is(err, task.ErrReviewNotCurrent) {
		return fmt.Errorf("end the review in progress: %w", err)
	}
	return nil
}

// anyModel: every other model may answer the review, not only Codex.
func (r *Record) anyModel() bool { return r.Review == tasktier.ReviewCheck || r.AnyModel }

// Told wakes the reviews of the commit that wait for the verdict of another one.
func (a Asked) Told(ctx context.Context, taskID bson.ObjectID, sha string) error {
	rs, err := a.Records.ByTask(ctx, taskID)
	if err != nil {
		return err
	}
	for i := range rs {
		if r := &rs[i]; r.State == StateRequested && !r.Stale && r.takesSeat() && strings.EqualFold(r.SHA, sha) {
			if err = a.Verdicts.Wake(ctx, r.ID); err != nil {
				return fmt.Errorf("wake the review of %s: %w", r.ShortSHA(), err)
			}
		}
	}
	return nil
}
