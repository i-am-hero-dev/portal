package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// RepoDefaults tells which repo a project's runs use when the task names
// none (HERO-183). The run defaults service implements it.
type RepoDefaults interface {
	// DefaultRepo returns owner/name, or "" when the project has none.
	DefaultRepo(ctx context.Context, projectID bson.ObjectID) (string, error)
}

// SetRepoDefaults enables the project's default repo. Optional: nil keeps
// every run without a repo: tag in a scratch folder.
func (s *Runs) SetRepoDefaults(d RepoDefaults) { s.repoDefaults = d }

// applyDefaultRepo gives a run that names no repo a repo of its project:
// the default the owner chose (HERO-183), or else the project's only repo
// (HERO-304). A project with several repos and no default refuses the run
// (the agent would work in an empty folder and its changes would go
// nowhere, as on HERO-280); a project with no repos runs in scratch.
// It leaves alone a run that has repos (the task's repo: tags win), a
// resume (it continues a session that lives in its own folder, scratch or
// not) and a take-over (it reuses the agent run's folders). A database
// error is returned: silently running in scratch instead would hide a
// misconfiguration.
func (s *Runs) applyDefaultRepo(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	if len(r.Repos) > 0 || r.ResumeSession != "" || r.TakeOver {
		return nil
	}
	repo := ""
	if s.repoDefaults != nil {
		var err error
		if repo, err = s.repoDefaults.DefaultRepo(ctx, t.ProjectID); err != nil {
			return fmt.Errorf("project default repo: %w", err)
		}
	}
	if repo == "" {
		return s.applyOnlyRepo(ctx, t, r)
	}
	if err := s.checkDefaultRepo(ctx, t, repo); err != nil {
		return err
	}
	r.Repos, r.RepoFromDefault = []string{repo}, true
	return nil
}

// applyOnlyRepo: with no default chosen, a project with one confirmed repo
// runs in it, one with several refuses, one with none stays in scratch.
// Repos that still wait for the owner's confirmation are not counted: a
// run cannot use them yet.
func (s *Runs) applyOnlyRepo(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	if s.repoRoutes == nil {
		return nil
	}
	repos, _, err := tags.ProjectRepoSets(ctx, s.repoRoutes, t.ProjectID.Hex())
	if err != nil {
		return err
	}
	switch len(repos) {
	case 0:
		return nil
	case 1:
		// Marked as from the default: the run line names it and the lease
		// re-checks that it is still the project's.
		r.Repos, r.RepoFromDefault = repos, true
		return nil
	}
	slices.Sort(repos)
	return errx.Validation("the project has several repos (" + strings.Join(repos, ", ") +
		"): choose repo:<owner/name> on the task, or set a default repo in Settings → Runners")
}

// checkDefaultRepo refuses a default repo that left the project since it
// was chosen (remove_repo): the run would get no push token for it. It is a
// refusal, so a queued run is failed with this reason instead of waiting.
func (s *Runs) checkDefaultRepo(ctx context.Context, t *taskmodel.Task, repo string) error {
	if s.repoRoutes == nil {
		return nil
	}
	current, pending, err := tags.ProjectRepoSets(ctx, s.repoRoutes, t.ProjectID.Hex())
	if err != nil {
		return err // not a refusal: a database hiccup must not fail the run
	}
	if slices.Contains(pending, repo) {
		return tags.PendingError(repo)
	}
	if !slices.Contains(current, repo) {
		return errx.Validation("the project's default repo " + repo + " is no longer a repo of this project: change it in Settings → Runners")
	}
	return nil
}
