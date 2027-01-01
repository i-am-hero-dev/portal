package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ReviewEnder takes the review in progress off a task.
type ReviewEnder interface {
	EndReview(ctx context.Context, taskID, reviewID string) error
}

// EndTrail reads the events of a run that tell what it stopped at.
type EndTrail interface {
	EndTrail(ctx context.Context, r *model.Run) ([]model.SessionEvent, error)
}

// ReadingExpirer ends a reading that got no answer.
type ReadingExpirer interface {
	ExpireReading(ctx context.Context, taskID, id bson.ObjectID) error
}

// CommitReviewEnds frees the task of a commit review whose run is over without
// a verdict: the review in progress would hold it for two hours. The waiter
// tells it of every run that is over. All fields but Now are required.
type CommitReviewEnds struct {
	Runs  runner.RunStorage
	Trail EndTrail
	Tasks interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	// Comment says on the task why there is no verdict. A comment with this id that is
	// there already stays, and is no error: two calls for one run write one.
	Comment func(ctx context.Context, id, taskID bson.ObjectID, text string) error
	// Written are the comments of the task: a session that answers a decision has
	// no review in progress to end.
	Written interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	Reviews ReviewEnder
	// Readings frees a task whose text a session did not read to the end.
	Readings ReadingExpirer
	// Now is the clock of the app for the marks, utc.Now when nil.
	Now func() time.Time
	// FinishReading writes what is missing of the saved answer in the reading of t.
	FinishReading func(ctx context.Context, t *taskmodel.Task) error
}

// RunEnded can be told twice, and is told again after an error. A verdict ended
// its review before the run was over, so a review still in progress has none.
func (s *CommitReviewEnds) RunEnded(ctx context.Context, tenantID string, runID bson.ObjectID) error {
	r, err := s.Runs.Get(ctx, tenantID, runID)
	if errors.Is(err, runner.ErrRunNotFound) || err == nil && (r.CommitReview == nil || model.IsLive(r.State)) {
		return nil
	}
	if err != nil {
		return err
	}
	ctx = actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: "commit-review", Type: actor.TypeSystem, Name: "iamhero"})
	t, err := s.Tasks.FindByID(ctx, r.TaskID)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the reviewed task: %w", err)
	}
	c := r.CommitReview
	if !c.Decision.IsZero() {
		return s.decisionEnded(ctx, r)
	}
	if !c.Reading.IsZero() {
		return s.readingEnded(ctx, r, t)
	}
	if t.ReviewHold == nil || t.ReviewHold.ID != c.ReviewID {
		return nil
	}
	if !c.NoVerdict {
		trail, terr := s.Trail.EndTrail(ctx, r)
		if terr != nil {
			return fmt.Errorf("read what the review stopped at: %w", terr)
		}
		next, nerr := s.howToGoOn(ctx, t, r, t.ReviewHold.ShortSHA())
		if nerr != nil {
			return nerr
		}
		// Last, as the reads above take time: a review that ended meanwhile is left alone.
		over, oerr := s.reviewOver(ctx, r)
		if oerr != nil || over {
			return oerr
		}
		why, werr := s.Runs.KeepCause(ctx, r.TenantID, r.ID, model.EndCause(r, trail))
		if werr != nil {
			return fmt.Errorf("keep why the review has no verdict: %w", werr)
		}
		if err = s.silent(ctx, r, true, fmt.Sprintf("The hosted %s review of %s gave no verdict: %s. %s", reviewerOf(c), t.ReviewHold.ShortSHA(), why, next)); err != nil {
			return fmt.Errorf("say that the review has no verdict: %w", err)
		}
	}
	// Last: with the review gone a repeat would do nothing of the above.
	if err = s.Reviews.EndReview(ctx, t.ID.Hex(), c.ReviewID.Hex()); err != nil && !errors.Is(err, task.ErrReviewNotCurrent) {
		return fmt.Errorf("end the review: %w", err)
	}
	return nil
}

// reviewOver reports whether the review needs no report: a verdict, end_review or a newer head
// took it off the task, or the run's verdict is stored and its hold still to be cleared. The
// verdict's writer clears it: ending it here would make the verdict late.
func (s *CommitReviewEnds) reviewOver(ctx context.Context, r *model.Run) (bool, error) {
	t, err := s.Tasks.FindByID(ctx, r.TaskID)
	if errors.Is(err, task.ErrTaskNotFound) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the reviewed task again: %w", err)
	}
	if t.ReviewHold == nil || t.ReviewHold.ID != r.CommitReview.ReviewID {
		return true, nil
	}
	comments, err := s.Written.FindByTaskID(ctx, r.TaskID)
	if err != nil {
		return false, fmt.Errorf("load the comments of %s: %w", r.TaskKey, err)
	}
	return slices.ContainsFunc(comments, func(c *taskmodel.Comment) bool {
		return c.Review != nil && strings.HasSuffix(c.AuthorID, "#"+r.ReviewerID())
	}), nil
}

// silent says on the task that r ended without an answer, then marks r. The run
// gives the comment its id, so calls at once, or one more after the mark failed, leave one
// comment and the first mark. event: the orchestrator is told of the end by the time of the
// mark, at least the one read here after the comment: a run that looked while that was written has not seen
// the end, and would hide an earlier time from the next one.
func (s *CommitReviewEnds) silent(ctx context.Context, r *model.Run, event bool, text string) error {
	if err := s.Comment(ctx, r.ID, r.TaskID, text); err != nil {
		return err
	}
	var at time.Time
	if event {
		now := s.Now
		if now == nil {
			now = utc.Now
		}
		at = now()
	}
	_, err := s.Runs.MarkNoVerdict(ctx, r.TenantID, r.ID, at)
	return err
}

func reviewerOf(c *model.CommitReview) string {
	if c.Model != "" {
		return "Claude"
	}
	return "Codex"
}

// decisionEnded says on the task that the session gave no answer, once.
func (s *CommitReviewEnds) decisionEnded(ctx context.Context, r *model.Run) error {
	if r.CommitReview.NoVerdict {
		return nil
	}
	why := r.Reason
	if why == "" {
		why = "its session ended without one"
	}
	runs, err := s.Runs.DecisionRuns(ctx, r.TaskID, r.CommitReview.Decision, 0)
	if err != nil {
		return fmt.Errorf("load the hosted sessions of %s: %w", r.TaskKey, err)
	}
	// Read last: an answer that came during the reads above counts.
	comments, err := s.Written.FindByTaskID(ctx, r.TaskID)
	if err != nil {
		return fmt.Errorf("load the comments of %s: %w", r.TaskKey, err)
	}
	if DecisionAnswered(r, comments) {
		return nil
	}
	next := "Another one can start."
	if silentRuns(runs) >= maxNoVerdict {
		next = "No other one starts for this comment: ask an open Codex session."
	}
	if err = s.silent(ctx, r, true, fmt.Sprintf("The hosted Codex session gave no answer to the decision comment %s: %s. %s", r.CommitReview.Decision.Hex(), why, next)); err != nil {
		return fmt.Errorf("say that the decision has no answer: %w", err)
	}
	return nil
}

// Ended says why the run gave no verdict, "" while it works.
func (s *CommitReviews) Ended(ctx context.Context, runID bson.ObjectID) (string, error) {
	return s.asReviewRuns().Ended(ctx, tenant.MustGet(ctx), runID)
}

// VerdictCode is what the verdict of the run has to name, "" when its runner gave none.
func (s *CommitReviews) VerdictCode(ctx context.Context, runID bson.ObjectID) (string, error) {
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), runID)
	if err != nil || r.CommitReview == nil {
		return "", err
	}
	return r.CommitReview.VerdictCode, nil
}
