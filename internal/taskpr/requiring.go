package taskpr

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Why the rules of a repo cannot be read until somebody changes something on GitHub.
var (
	// ErrNotConnected: the GitHub App is not on the repo, or not for this account.
	// Most such repos never were; one that asked for pull requests before was.
	ErrNotConnected = errors.New("the iamhero GitHub App is not connected to the repo")
	// ErrNoPermission: the App is on the repo and may not read it.
	ErrNoPermission = errors.New("the iamhero GitHub App may not read the repo")
)

// Policies remembers which repos asked for pull requests, so that one that the App can
// no longer read is not taken for one that never asked. The tenant comes from ctx.
type Policies interface {
	// Asked tells whether the repo asked for them when it was last read; known is false
	// when no read of it was ever stored.
	Asked(ctx context.Context, repo string) (asks, known bool, err error)
	// Keep stores what the repo says now.
	Keep(ctx context.Context, repo string, asks bool) error
}

// requiring splits the repos by whether their default branch asks for a pull request.
func (s *Service) requiring(ctx context.Context, t *taskmodel.Task, repos []string) (required, others []string, err error) {
	for _, repo := range repos {
		asks, err := s.asks(ctx, t, repo)
		switch {
		case err != nil:
			return nil, nil, err
		case asks:
			required = append(required, repo)
		default:
			others = append(others, repo)
		}
	}
	return required, others, nil
}

// asks reads whether the repo asks for a pull request. No access is a no only for a repo
// that the App is not on, that is not known to have asked and where the task has no pull
// request on record: with one the App was there, so a missing row proves nothing.
func (s *Service) asks(ctx context.Context, t *taskmodel.Task, repo string) (bool, error) {
	what := "whether " + repo + " asks for a pull request"
	p, err := again(ctx, func() (prpolicy.Policy, error) { return s.GitHub.Rules(ctx, tenant.MustGet(ctx), repo) })
	switch {
	case err == nil:
		if err = s.Policies.Keep(ctx, repo, p.Required); err != nil {
			return false, fmt.Errorf("remember %s: %w", what, err)
		}
		return p.Required, nil
	case errors.Is(err, prpolicy.ErrUnusable):
		return false, errx.Validation(what + " is not known. Nothing is saved: have the file corrected, then report again").Wrap(err)
	case errors.Is(err, ErrNoPermission):
		return false, s.noAccess(ctx, repo, "may not read its files, so "+what+" is not known", err)
	case errors.Is(err, ErrNotConnected):
		asked, known, findErr := s.Policies.Asked(ctx, repo)
		if findErr != nil {
			return false, fmt.Errorf("%s: %w", what, findErr)
		}
		if asked {
			return false, s.noAccess(ctx, repo, "is no longer connected to it, and it asked for a pull request when it was last read", err)
		}
		if known {
			return false, nil
		}
		prs, findErr := s.recorded(ctx, t)
		if findErr != nil {
			return false, fmt.Errorf("%s: %w", what, findErr)
		}
		if slices.ContainsFunc(prs, func(p automerge.RunPR) bool { return p.Repo == repo }) {
			return false, s.noAccess(ctx, repo, "is no longer connected to it, and the task has a pull request there, so "+what+" is not known", err)
		}
		return false, nil
	}
	return false, s.notRead(ctx, what, err)
}

// noteAsks stores what the repo asks for before a pull request is opened there, in case
// the App loses it before the hand-over. When that fails nothing may be opened. Rules
// that the App cannot use or read count as asking, until a later read says otherwise.
func (s *Service) noteAsks(ctx context.Context, repo string) error {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	p, err := again(ctx, func() (prpolicy.Policy, error) { return s.GitHub.Rules(ctx, tenant.MustGet(ctx), repo) })
	asks := p.Required
	switch {
	case errors.Is(err, ErrNotConnected):
		// Opening asks for its own access and could get it a moment later.
		logctx.L(ctx, s.Log).Warn("open_pr: the App is not connected to the repo", zap.String("repo", repo), zap.Error(err))
		return errx.Conflict(repo + ": the iamhero GitHub App is not connected to it, or not for this account. Nothing is opened: have the owner connect the App to the repo, then call open_pr again")
	case errors.Is(err, prpolicy.ErrUnusable), errors.Is(err, ErrNoPermission):
		asks = true
	case err != nil:
		logctx.L(ctx, s.Log).Warn("open_pr: the rules of the repo are not read", zap.String("repo", repo), zap.Error(err))
		return errx.Conflict("whether " + repo + " asks for a pull request could not be read from GitHub. Nothing is opened: call open_pr again in a minute")
	}
	if err = s.Policies.Keep(ctx, repo, asks); err != nil {
		return fmt.Errorf("nothing is opened, call open_pr again: remember what %s asks for: %w", repo, err)
	}
	return nil
}

// noAccess is the answer when only the owner can make the repo readable again.
func (s *Service) noAccess(ctx context.Context, repo, why string, err error) error {
	logctx.L(ctx, s.Log).Warn("hand-over: no access to the repo", zap.String("repo", repo), zap.Error(err))
	return errx.Conflict(repo + ": the iamhero GitHub App " + why + ". Nothing is saved: have the owner give the App access to the repo again, or take the repo out of the project, then report again")
}
