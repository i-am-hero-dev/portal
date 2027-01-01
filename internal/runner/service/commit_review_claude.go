package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ErrNoClaudeHost is a refusal: no wait makes an old runner able to do it.
var ErrNoClaudeHost = errx.Conflict("no computer of yours hosts Claude reviews: update its runner and turn keeperSessions on, or give the review to an open session of another model")

// claudeFor is machineFor for a Claude reviewer, chosen by the caller so that it did
// none of the work. A machine that is off for a while counts: no open session could
// be asked in its place, and the time of the attempt bounds the wait.
func (s *CommitReviews) claudeFor(ctx context.Context, t *taskmodel.Task, sha string) (*model.Runner, []*taskmodel.Comment, error) {
	need := model.ClaudeCommits
	if sha == "" {
		need = model.ClaudeReports
	}
	machine, err := seenLast(ctx, s.Machines, model.SessionPipeline, need)
	if err != nil {
		return nil, nil, err
	}
	if machine == nil {
		return nil, nil, ErrNoClaudeHost
	}
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return nil, nil, err
	}
	if err = s.withinRounds(ctx, t, comments); err != nil {
		return nil, nil, err
	}
	return machine, comments, s.repeats(ctx, t, sha, "Claude", comments)
}

// errNoPick: the app wired nothing that could tell the models of the work.
var errNoPick = errx.Conflict("this server cannot tell which models did the work, because its GitHub App is not set up: give the session_id of an open session of another model")

// ByCodex reports whether Codex did a part of the work of t, so that it must not review it.
func (s *CommitReviews) ByCodex(ctx context.Context, t *taskmodel.Task) (bool, error) {
	worked, _, err := s.codexWorked(ctx, t)
	return worked, err
}

// ReadyClaude is Ready for a Claude reviewer. It returns the model for the start, one that
// did none of the work.
func (s *CommitReviews) ReadyClaude(ctx context.Context, t *taskmodel.Task, sha string) (string, error) {
	rn, _, err := s.claudeFor(ctx, t, sha)
	if err != nil {
		return "", err
	}
	if s.Claude == nil {
		return "", errNoPick
	}
	picked, err := s.Claude(ctx, t, sha)
	if err != nil {
		return "", err
	}
	if err = s.loginFree(ctx, t, rn, picked); err != nil {
		return "", err
	}
	return picked, mayReview(ctx, s.Budget, t.ProjectID)
}

// Picked reports whether the run is one that iamhero started to review the task, with a
// Claude model that did none of the work.
func (s *CommitReviews) Picked(ctx context.Context, t *taskmodel.Task, runID bson.ObjectID) (bool, error) {
	job, err := s.reviewOf(ctx, t, runID)
	return job != nil && job.Model != "", err
}

// PickedCodex reports whether the run is a Codex review of a report of the task that iamhero
// started; a decision or a reading run reviews none.
func (s *CommitReviews) PickedCodex(ctx context.Context, t *taskmodel.Task, runID bson.ObjectID) (bool, error) {
	job, err := s.reviewOf(ctx, t, runID)
	return job != nil && job.Model == "" && !job.Report.IsZero(), err
}

// reviewOf is the review that the run does for the task, nil when it does none.
func (s *CommitReviews) reviewOf(ctx context.Context, t *taskmodel.Task, runID bson.ObjectID) (*model.CommitReview, error) {
	r, err := s.Runs.Get(ctx, t.TenantID, runID)
	if errors.Is(err, runner.ErrRunNotFound) {
		return nil, nil
	}
	if err != nil || r.TaskID != t.ID {
		return nil, err
	}
	return r.CommitReview, nil
}

// HostedRuns does the checks of a Claude model as hosted commit reviews, with the
// prompt, the limits and the budget of those that Codex does. A security review looks
// for something else and stays a run of its own kind.
type HostedRuns struct {
	*ReviewRuns
	Hosted *CommitReviews
	Tasks  interface {
		Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	// Note says where the review of a commit starts, "" for nothing. nil: it never does.
	Note func(ctx context.Context, t *taskmodel.Task, repo, sha string) (string, error)
}

var _ reaction.Runs = (*HostedRuns)(nil)

// Start implements reaction.Runs. The run and the review it answers have the id of
// the attempt.
func (s *HostedRuns) Start(ctx context.Context, rec *reaction.Record, a *reaction.Attempt) error {
	if rec.Review == tasktier.ReviewSecurity || a.Session == "" { // or an attempt from before checks were hosted
		return s.ReviewRuns.Start(ctx, rec, a)
	}
	t, err := s.Tasks.Get(ctx, rec.TaskID)
	if err != nil {
		return err
	}
	in := &runner.CommitReviewStart{RunID: a.RunID, ReviewID: a.RunID, Task: t, SHA: rec.SHA, Model: a.Model, Release: rec.ForRelease}
	if s.Note != nil && !rec.ForRelease {
		in.Note = func(ctx context.Context) string {
			note, nerr := s.Note(ctx, t, rec.Repo, rec.SHA)
			if nerr != nil {
				logctx.L(ctx, zap.L()).Warn("a review starts without the note on its merge", zap.String("sha", rec.SHA), zap.Error(nerr))
			}
			return note
		}
	}
	err = s.Hosted.Start(actor.WithOwner(ctx, rec.OwnerID), in)
	var later *reaction.NotNow
	if errors.As(err, &later) {
		return err
	}
	if isRefusal(err) {
		return &reaction.Refusal{Why: err.Error()}
	}
	return err
}
