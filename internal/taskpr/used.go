package taskpr

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Projects knows whether a task of a project ever had a pull request. The tenant comes from ctx.
type Projects interface {
	HasPRs(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// Used reports whether the project works through pull requests: a task of it had one, or a
// repo asks for them. GitHub is asked only about a repo whose rules were never read.
func (s *Service) Used(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	if used, err := s.Projects.HasPRs(ctx, projectID); used || err != nil {
		return used, err
	}
	repos, err := s.Repos(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("load the repos of the project: %w", err)
	}
	github, cancel := context.WithTimeout(ctx, readTime) // for all the repos together
	defer cancel()
	for _, repo := range repos {
		asks, known, err := s.Policies.Asked(ctx, repo)
		if err == nil && !known {
			asks, err = s.firstRead(github, repo)
		}
		if asks || err != nil {
			return asks, err
		}
	}
	return false, nil
}

// firstRead reads what a repo asks for that no hand-over or open_pr has read yet. Nothing
// is kept: theirs are the reads that are, and a late write here could overwrite a newer one.
func (s *Service) firstRead(ctx context.Context, repo string) (bool, error) {
	p, err := again(ctx, func() (prpolicy.Policy, error) { return s.GitHub.Rules(ctx, tenant.MustGet(ctx), repo) })
	switch {
	case errors.Is(err, ErrNotConnected):
		return false, nil
	case errors.Is(err, prpolicy.ErrUnusable), errors.Is(err, ErrNoPermission):
		return true, nil // as open_pr takes them
	case err != nil:
		return false, errx.Conflict("whether " + repo + " asks for a pull request could not be read from GitHub. Nothing is stored: try again in a minute").Wrap(err)
	}
	return p.Required, nil
}
