package service

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ErrNoReadingHost: no hosted session can read the text of a task now.
var ErrNoReadingHost = errx.Conflict("no computer of yours that is on hosts Codex sessions that read a task before the work (an up-to-date runner with codexSessions on): give the session_id of an open Codex session listed for reviews. Without one the task waits")

// readingMachine is the machine whose hosted Codex reads this text of t.
func (s *CommitReviews) readingMachine(ctx context.Context, t *taskmodel.Task, hash string) (*model.Runner, error) {
	machine, err := s.host(ctx, model.CodexReadings)
	if err != nil {
		return nil, err
	}
	if machine == nil {
		return nil, ErrNoReadingHost
	}
	runs, err := s.Runs.ReadingRuns(ctx, t.ID, hash, 50)
	if err != nil {
		return nil, fmt.Errorf("load the hosted sessions of %s: %w", t.Key, err)
	}
	if n := unanswered(runs); n >= maxNoVerdict {
		return nil, errx.Conflict(fmt.Sprintf("%d hosted Codex sessions gave no answer about this text: read why in the comments of %s, or give the session_id of an open Codex session", n, t.Key))
	}
	return machine, nil
}

// unanswered counts the runs that ended by themselves and gave no answer. The end of
// each of them marked it: an answered one is not counted.
func unanswered(runs []*model.Run) int {
	return silentRuns(slices.DeleteFunc(slices.Clone(runs), func(r *model.Run) bool { return !r.CommitReview.NoVerdict }))
}

// readingEnded frees the task when the session of r gave no answer about its text,
// and says so there.
func (s *CommitReviewEnds) readingEnded(ctx context.Context, r *model.Run, t *taskmodel.Task) error {
	id := r.CommitReview.Reading
	if t.Reading == nil || t.Reading.ID != id {
		return nil
	}
	if t.Reading.Outcome != "" || t.Reading.Ended != "" {
		return nil
	}
	// First, so that an answer saved a moment ago is seen below, not reported as none.
	if err := s.Readings.ExpireReading(ctx, t.ID, id); err != nil {
		return fmt.Errorf("end the reading: %w", err)
	}
	t, err := s.Tasks.FindByID(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load the task again: %w", err)
	}
	if t.Reading == nil || t.Reading.ID != id || t.Reading.Outcome != "" {
		return nil
	}
	if t.Reading.Answer != nil { // its session ended before all of it was written
		if err = s.FinishReading(ctx, t); err != nil {
			return fmt.Errorf("finish the answer about the text of %s: %w", t.Key, err)
		}
		return nil
	}
	if !r.CommitReview.NoVerdict {
		why := r.Reason
		if why == "" {
			why = "its session ended without one"
		}
		runs, err := s.Runs.ReadingRuns(ctx, t.ID, r.CommitReview.ReadHash, 50)
		if err != nil {
			return fmt.Errorf("load the hosted sessions of %s: %w", t.Key, err)
		}
		next := "Another one can start."
		if unanswered(runs)+1 >= maxNoVerdict { // this one is not marked yet
			next = "No other one starts for this text: ask an open Codex session, or change the text."
		}
		if err = s.silent(ctx, r, false, "The hosted Codex session that read the text of this task gave no answer: "+why+". "+next); err != nil {
			return fmt.Errorf("say that the reading has no answer: %w", err)
		}
	}
	return nil
}

// MayRead says why no hosted session can read the text of t now, nil when one can: what
// Start asks, without starting it.
func (s *CommitReviews) MayRead(ctx context.Context, t *taskmodel.Task) error {
	if err := mayReview(ctx, s.Budget, t.ProjectID); err != nil {
		return err
	}
	machine, err := s.readingMachine(ctx, t, t.TextHash())
	if err != nil {
		return err
	}
	if err = s.loginFree(ctx, t, machine, ""); err != nil {
		return err
	}
	_, err = s.reposOf(ctx, t.ProjectID)
	return err
}

// reposOf are the confirmed repos of the project, at least one.
func (s *CommitReviews) reposOf(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	repos, err := s.Repos(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list the project's repos: %w", err)
	}
	if len(repos) == 0 {
		return nil, errx.Conflict("the project has no confirmed repo, so a hosted session cannot read its code: confirm one, or give the session_id of an open Codex session")
	}
	return repos, nil
}

// FirstWork records that a task was worked on: its text is not read before the work any more.
type FirstWork interface {
	HandedOut(ctx context.Context, taskID bson.ObjectID, skipped *taskmodel.ReadingSkip) error
}

// SetFirstWork has the runs that no dispatcher starts recorded on their task.
func (s *Runs) SetFirstWork(f FirstWork) { s.firstWork = f }

func (s *Runs) workBegan(ctx context.Context, r *model.Run) {
	if s.firstWork == nil {
		return
	}
	if err := s.firstWork.HandedOut(context.WithoutCancel(ctx), r.TaskID, nil); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("a started run is not recorded as work on its task", zap.String("task", r.TaskKey), zap.Error(err))
	}
}
