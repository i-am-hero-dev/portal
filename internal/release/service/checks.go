package service

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// GitHub's own limit for the name of a check run is 100 characters.
const maxChecks, maxCheckName = 20, 100

// SetChecks is SetChecksFrom that keeps where they must have passed.
func (s *Service) SetChecks(ctx context.Context, projectID bson.ObjectID, names []string) ([]string, error) {
	return s.SetChecksFrom(ctx, projectID, names, "")
}

// SetChecksFrom says which checks a commit must have passed to ship, and where: from
// is one of model.ChecksFrom*, "" keeps what is set. It returns the cleaned list. An
// empty one means that nothing ships.
func (s *Service) SetChecksFrom(ctx context.Context, projectID bson.ObjectID, names []string, from string) ([]string, error) {
	if from != "" && from != model.ChecksFromMain && from != model.ChecksFromPull {
		return nil, errx.Validation("the checks are taken from main or from pull_request")
	}
	out := []string{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		switch {
		case n == "" || slices.Contains(out, n):
			continue
		case utf8.RuneCountInString(n) > maxCheckName || strings.IndexFunc(n, unicode.IsControl) >= 0:
			return nil, errx.Validation("a check name is at most 100 characters on one line")
		}
		out = append(out, n)
	}
	if len(out) > maxChecks {
		return nil, errx.Validation("at most 20 checks")
	}
	if err := s.cfg.Lines.SetChecks(ctx, projectID, out, from); err != nil {
		return nil, err
	}
	s.changed(ctx, projectID)
	// A check that finished while nobody required it woke no read.
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if l.Repo != "" {
		s.refresh(ctx, l.Repo)
	}
	return out, nil
}
