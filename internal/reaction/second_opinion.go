package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// SecondOpinion tells whether a review is of another model than the work. That
// the reviewer is another session was checked when the verdict was posted.
type SecondOpinion struct {
	Workers  *Workers
	Commits  Commits
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	// Codex lists the tasks that a hosted Codex session worked on.
	Codex interface {
		CodexWorked(ctx context.Context, taskIDs []bson.ObjectID) ([]bson.ObjectID, error)
	}
	// Picked reports whether iamhero started the run to review the task, with a model
	// that it chose because it did none of the work. nil: it starts none.
	Picked func(ctx context.Context, t *taskmodel.Task, runID bson.ObjectID) (bool, error)
	// PickedCodex is Picked for a Codex review that iamhero started; nil = none counts as one.
	PickedCodex func(ctx context.Context, t *taskmodel.Task, runID bson.ObjectID) (bool, error)
}

// Missing says why the ok c on the commit sha is no second opinion, "" when it is
// one. A person's ok is, and so is one of a reviewer that iamhero picked itself.
// Which model a Claude session is, and which models did the work, must be known.
func (s *SecondOpinion) Missing(ctx context.Context, t *taskmodel.Task, repo, sha string, c *taskmodel.Comment) (string, error) {
	if c.AuthorType != string(actor.TypeAgent) {
		return "", nil
	}
	no := "the ok of " + t.Key + " at " + sha[:min(8, len(sha))] + " does not count: "
	if _, session, _ := strings.Cut(c.AuthorID, "#"); strings.HasPrefix(session, "codex-") {
		worked, err := s.codexWorked(ctx, t)
		if err != nil || !worked {
			return "", err
		}
		return no + "a Codex session did part of the work, so another model has to review it", nil
	}
	if picked, err := s.picked(ctx, t, c); err != nil || picked {
		return "", err
	}
	model, err := s.modelOf(ctx, c)
	if err != nil {
		return "", err
	}
	if model == "" {
		return no + "iamhero does not know the model of the session that gave it. A Codex session can review it", nil
	}
	commit, err := s.Commits.Find(ctx, t.TenantID, repo, sha)
	if err != nil {
		return "", fmt.Errorf("find the reviewed commit: %w", err)
	}
	authors, err := s.Workers.Authors(ctx, &Record{TaskID: t.ID, CreatedAt: c.CreatedAt, CommittedAt: commit.madeAt()})
	if errors.Is(err, ErrAuthorUnknown) {
		return no + "iamhero does not know which models did the work, so it may be the reviewer's own (" + model + "). A Codex session can review it", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the models that did the work: %w", err)
	}
	if hasFamily(authors.Main, model) {
		return no + "the reviewer's model (" + model + ") did the work too, so another model has to review it", nil
	}
	return "", nil
}

// picked: c is of a hosted Claude session. Its id alone proves nothing, any caller can
// name itself so.
func (s *SecondOpinion) picked(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment) (bool, error) {
	_, session, _ := strings.Cut(c.AuthorID, "#")
	runID, hosted := runnermodel.CommitReviewerRun(session)
	if !hosted || s.Picked == nil {
		return false, nil
	}
	return s.Picked(ctx, t, runID)
}

// CodexWorked tells whether a Codex session did part of the work of the task.
func (s *SecondOpinion) CodexWorked(ctx context.Context, t *taskmodel.Task) (bool, error) {
	return s.codexWorked(ctx, t)
}

func (s *SecondOpinion) codexWorked(ctx context.Context, t *taskmodel.Task) (bool, error) {
	runs, err := s.Codex.CodexWorked(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return false, fmt.Errorf("load the Codex runs of the task: %w", err)
	}
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("load the comments of the task: %w", err)
	}
	return len(runs) > 0 || taskmodel.WorkedByCodex(t, comments), nil
}

// modelOf is the model of the last answer the session is known to have given when
// it posted c; "" = not known. The answers of a turn are told when it ends, so
// this can be the one before.
func (s *SecondOpinion) modelOf(ctx context.Context, c *taskmodel.Comment) (string, error) {
	sid, err := s.Workers.Activity.SessionOfActor(ctx, c.AuthorID, c.CreatedAt)
	if err != nil || sid == "" {
		return "", err
	}
	used, err := s.Workers.Usage.UsageBySessions(ctx, []string{sid}, eventmodel.UsageRange{From: time.Unix(0, 0)})
	if err != nil {
		return "", fmt.Errorf("load the models of the reviewer: %w", err)
	}
	return lastAnswer(used, c.CreatedAt), nil
}
