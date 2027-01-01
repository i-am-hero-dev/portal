// Package wire builds the automatic reviews from the stores, for the hub and
// the waiter alike.
package wire

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	tokenstore "iamhero.dev/internal/apitoken/storage"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/reaction"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
)

// Planner reads what a hand-over needs. commits may be nil where nothing is
// planned (the hub only asks what holds a task).
func Planner(ses *mg.Session, tiers reaction.Tiers, commits reaction.Commits, store *reaction.Store, repos Repos, log *zap.Logger) *reaction.Planner {
	comments := taskstore.NewCommentMongoStorage(ses, log)
	return &reaction.Planner{
		Commits: commits, Settings: settings{defaults: runnerstore.NewDefaultStorage(ses), repos: repos}, Tiers: tiers,
		Reports: comments, Said: comments, Deliveries: deliverystore.New(ses), Store: store, Log: log,
	}
}

// Workers reads which models did a task's work.
func Workers(ses *mg.Session, log *zap.Logger) *reaction.Workers {
	events := eventstore.NewMongoStorage(ses)
	return &reaction.Workers{Intervals: events, Usage: events, Activity: events, Tokens: tokenstore.NewMongoStorage(ses), HandOvers: handOvers{taskstore.NewMongoStorage(ses, log), taskstore.NewCommentMongoStorage(ses, log)}, Runs: runnerstore.NewRunStorage(ses)}
}

type handOvers struct {
	tasks interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	reports interface {
		HandOvers(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
}

// HandedOver reads every move to review and every report that handed the task
// over; a report on a task in review moves nothing. The claims come from the same task.
// A step that iamhero took itself (Auto) hands nothing over.
func (h handOvers) HandedOver(ctx context.Context, taskID bson.ObjectID) (reaction.HandOver, error) {
	var out reaction.HandOver
	add := func(at time.Time, by, name, kind string) {
		if at.After(out.At) {
			out.At = at
		}
		if kind == string(actor.TypeAgent) {
			out.By = append(out.By, reaction.Reporter{ID: by, At: at, Codex: taskmodel.ByCodex(by, name)})
		}
	}
	t, err := h.tasks.FindByID(ctx, taskID)
	if err != nil {
		return out, fmt.Errorf("load the task: %w", err)
	}
	out.Claims = t.ClaimSpans()
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; c.To == taskmodel.StatusReview && !c.Auto {
			add(c.ChangedAt, c.ChangedBy, c.ActorName, c.ActorType)
		}
	}
	reports, err := h.reports.HandOvers(ctx, taskID)
	if err != nil {
		return out, err
	}
	for _, r := range reports {
		add(r.CreatedAt, r.AuthorID, r.AuthorName, r.AuthorType)
	}
	return out, nil
}

// Repos lists a project's confirmed repos, lower case.
type Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)

type settings struct {
	defaults *runnerstore.DefaultStorage
	repos    Repos
}

func (s settings) ReviewEvery(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	row, err := s.defaults.ForProject(ctx, projectID)
	if errors.Is(err, runnerstore.ErrNoRunDefault) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the run defaults: %w", err)
	}
	return row.ReviewEvery, nil
}

// Repos puts the default repo first: a short hash without a link is most likely there.
func (s settings) Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	all, err := s.repos(ctx, projectID)
	if err != nil {
		return nil, err
	}
	row, err := s.defaults.ForProject(ctx, projectID)
	if errors.Is(err, runnerstore.ErrNoRunDefault) {
		return all, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the run defaults: %w", err)
	}
	out := make([]string, 0, len(all))
	for _, r := range all {
		if r == row.DefaultRepo {
			out = append([]string{r}, out...)
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
