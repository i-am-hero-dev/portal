package service

import (
	"context"
	"fmt"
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
	def := ""
	if s.repoDefaults != nil {
		var err error
		if def, err = s.repoDefaults.DefaultRepo(ctx, t.ProjectID); err != nil {
			return fmt.Errorf("project default repo: %w", err)
		}
	}
	if s.repoRoutes == nil {
		if def == "" {
			return nil
		}
		r.Repos, r.RepoFromDefault = []string{def}, true // no way to check it here
		return nil
	}
	// The one rule shared with the task tiers: default repo (still confirmed),
	// else the only confirmed repo, else none.
	c, err := tags.EffectiveRepo(ctx, s.repoRoutes, t.ProjectID.Hex(), def)
	if err != nil {
		return err
	}
	if err := defaultRepoRefusal(&c, def); err != nil {
		return err
	}
	switch {
	case c.Repo != "":
		// Marked as from the default: the run line names it and the lease
		// re-checks that it is still the project's.
		r.Repos, r.RepoFromDefault = []string{c.Repo}, true
	case len(c.Several) > 0:
		return errx.Validation("the project has several repos (" + strings.Join(c.Several, ", ") +
			"): choose repo:<owner/name> on the task, or set a default repo in Settings → Runners")
	}
	return nil // no repo: the run stays in scratch
}

// defaultRepoRefusal turns a default repo that cannot be used into the
// run's refusal: still pending, or no longer a repo of the project.
func defaultRepoRefusal(c *tags.RepoChoice, def string) error {
	switch {
	case c.DefaultPending:
		return tags.PendingError(def)
	case c.DefaultGone:
		return errx.Validation("the project's default repo " + def + " is no longer a repo of this project: change it in Settings → Runners")
	}
	return nil
}

// checkDefaultRepo refuses a default repo that left the project since it
// was chosen (remove_repo): the run would get no push token for it. It is a
// refusal, so a queued run is failed with this reason instead of waiting.
func (s *Runs) checkDefaultRepo(ctx context.Context, t *taskmodel.Task, repo string) error {
	if s.repoRoutes == nil {
		return nil
	}
	c, err := tags.EffectiveRepo(ctx, s.repoRoutes, t.ProjectID.Hex(), repo)
	if err != nil {
		return err // not a refusal: a database hiccup must not fail the run
	}
	return defaultRepoRefusal(&c, repo)
}
