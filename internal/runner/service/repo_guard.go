package service

import (
	"context"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SetRepoRoutes makes runs re-check a task's repo: tags against the
// project's current repos (HERO-212). The tag check on write only guards
// the moment the tag is set; without this re-check, a repo removed from the
// project (remove_repo) would still run and still get App push tokens
// through tags added earlier. Optional: nil skips the check.
func (s *Runs) SetRepoRoutes(r tags.RouteLister) { s.repoRoutes = r }

// checkRepos refuses repos that are no longer repos of the task's project.
func (s *Runs) checkRepos(ctx context.Context, t *taskmodel.Task, repos []string) error {
	if s.repoRoutes == nil || len(repos) == 0 {
		return nil
	}
	current, pending, err := tags.ProjectRepoSets(ctx, s.repoRoutes, t.ProjectID.Hex())
	if err != nil {
		return err // not a refusal: a database hiccup must not fail the run
	}
	for _, r := range repos {
		// A proposed, unconfirmed repo is refused before anything is cloned,
		// mirrored or hooked (HERO-271).
		if slices.Contains(pending, strings.ToLower(r)) {
			return tags.PendingError(r)
		}
		if !slices.Contains(current, strings.ToLower(r)) {
			return errx.Validation("repo:" + r + " is no longer a repo of this project")
		}
	}
	return nil
}
