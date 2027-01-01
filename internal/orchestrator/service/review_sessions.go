package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/mg"
)

// ReviewSessions returns the ids of the sessions the orchestrator of the project may
// name as reviewers: those that only review, or, when there is none, those that get
// tasks.
func (s *Service) ReviewSessions(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.reviewers(ctx, set)
}

// reviewers are the chosen reviewers whose key may review; with none of those, the
// sessions for tasks.
func (s *Service) reviewers(ctx context.Context, set *model.Settings) ([]string, error) {
	if len(set.Reviewers) == 0 {
		return set.Sessions, nil
	}
	var may []string
	var err error
	if s.cfg.HandOuts != nil {
		may, err = s.cfg.HandOuts.MayReview(ctx, set.Reviewers)
	} else {
		may, err = s.notRefused(ctx, set)
	}
	if err != nil || len(may) > 0 {
		return may, err
	}
	return set.Sessions, nil
}

func (s *Service) notRefused(ctx context.Context, set *model.Settings) ([]string, error) {
	open, err := s.OpenSessions(ctx, set.ProjectID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(set.Reviewers), func(id string) bool {
		return slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id && o.Refuses(model.UseReviews) })
	}), nil
}

// On reports whether the orchestrator of the project is on, also while it is paused.
func (s *Service) On(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return false, err
	}
	return set.On, nil
}

// TaskSessions returns the ids of the sessions the orchestrator of the project may
// hand tasks to.
func (s *Service) TaskSessions(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return set.Sessions, nil
}

// TakesLetters reports whether the orchestrator of the project takes a letter of the caller's
// person now: it is on and runs for them.
func (s *Service) TakesLetters(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return false, err
	}
	return set.On && set.OwnerID != "" && set.OwnerID == mg.OwnerOf(ctx), nil
}
