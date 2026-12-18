package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// RunDefaults manages projects' default run mode and machine (HERO-196).
type RunDefaults struct {
	store    *storage.DefaultStorage
	projects Projects
	tasks    Tasks
	runners  interface {
		List(ctx context.Context) ([]*model.Runner, error)
	}
	// routes lists a project's repos for the default repo (HERO-183);
	// optional: without it a default repo cannot be set.
	routes tags.RouteLister
}

// SetRepoRoutes enables the default repo: it must be one of the project's repos.
func (d *RunDefaults) SetRepoRoutes(r tags.RouteLister) { d.routes = r }

// NewRunDefaults creates the service. runners is the runner service: a
// default machine must be one of the owner's paired runners.
func NewRunDefaults(store *storage.DefaultStorage, projects Projects, tasks Tasks, runners interface {
	List(ctx context.Context) ([]*model.Runner, error)
},
) *RunDefaults {
	return &RunDefaults{store: store, projects: projects, tasks: tasks, runners: runners}
}

// Set stores the defaults of the project with key projectKey. mode "",
// runnerID "" and repo "" mean "no default" for that part. repo is owner/name
// of one of the project's repos (HERO-183). autoMerge turns on auto-merge of
// the project's agent PRs (HERO-171); false is the default. requiredChecks is
// a comma separated list of check names the merge requires (HERO-263).
// pipeline is the project's default pipeline for agent runs ("" = built in).
func (d *RunDefaults) Set(ctx context.Context, projectKey, mode, runnerID, repo string, autoMerge bool, requiredChecks, pipeline string) error {
	switch mode {
	case "", model.ModeTest, model.ModeAuto, model.ModeHandsOn:
	default:
		return errx.Validation("unknown run mode " + mode)
	}
	ps, err := d.projects.List(ctx)
	if err != nil {
		return err
	}
	checks, err := ParseRequiredChecks(requiredChecks)
	if err != nil {
		return err
	}
	pipeline = strings.ToLower(strings.TrimSpace(pipeline))
	if pipeline != "" && !model.PipelineRe.MatchString(pipeline) {
		return errx.Validation(pipeline + " is not a pipeline name (name@vN, e.g. review@v1)")
	}
	row := &model.RunDefault{Pipeline: pipeline, RequiredChecks: checks, TenantID: tenant.MustGet(ctx), ProjectKey: projectKey, Mode: mode, AutoMerge: autoMerge}
	for _, p := range ps {
		if p.Key == projectKey {
			row.ProjectID = p.ID
		}
	}
	if row.ProjectID.IsZero() {
		return errx.Validation("unknown project " + projectKey)
	}
	if runnerID != "" {
		rn, err := d.ownRunner(ctx, runnerID)
		if err != nil {
			return err
		}
		// A default that could never lease would hang every run until the
		// lease timeout: refuse the pair now. No mode = any mode is later
		// picked by hand, so only a set mode is checked.
		if mode != "" && !rn.CanDo(mode) {
			return errx.Validation("that machine cannot do " + mode + " runs (it reports: " + strings.Join(rn.Status.Modes, ", ") + ")")
		}
		row.RunnerID = &rn.ID
	}
	if repo = strings.ToLower(strings.TrimSpace(repo)); repo != "" {
		if err := d.checkRepo(ctx, row.ProjectID, repo); err != nil {
			return err
		}
		row.DefaultRepo = repo
	}
	if row.Mode == "" && row.RunnerID == nil && row.DefaultRepo == "" && !row.AutoMerge && len(row.RequiredChecks) == 0 && row.Pipeline == "" {
		return d.store.Delete(ctx, row.ProjectID)
	}
	return d.store.Put(ctx, row)
}

// ownRunner finds the owner's paired, not revoked runner. A database error
// is returned as such, not as "not your runner" (HERO-214).
func (d *RunDefaults) ownRunner(ctx context.Context, raw string) (*model.Runner, error) {
	rs, err := d.runners.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	for _, r := range rs {
		if r.ID.Hex() == raw && r.RevokedAt == nil {
			return r, nil
		}
	}
	return nil, errx.Validation("that machine is not one of your paired runners")
}

// Clear removes the defaults saved under projectKey. Unlike Set it does not
// need the project to exist: a deleted or renamed project must not leave an
// un-removable row (HERO-214).
func (d *RunDefaults) Clear(ctx context.Context, projectKey string) error {
	return d.store.DeleteByKey(ctx, projectKey)
}

// ProjectKeys lists the tenant's project keys for the defaults form, so the
// form does not depend on the endpoints feature being on (HERO-214).
func (d *RunDefaults) ProjectKeys(ctx context.Context) ([]string, error) {
	ps, err := d.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(ps))
	for _, p := range ps {
		keys = append(keys, p.Key)
	}
	return keys, nil
}

// List returns the tenant's defaults.
func (d *RunDefaults) List(ctx context.Context) ([]*model.RunDefault, error) {
	return d.store.List(ctx)
}

// ForTask returns the defaults of the task's project, nil when none.
func (d *RunDefaults) ForTask(ctx context.Context, taskID string) (*model.RunDefault, error) {
	t, err := d.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	row, err := d.store.ForProject(ctx, t.ProjectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return nil, nil //nolint:nilnil // no defaults is a normal answer
	}
	return row, err
}

// checkRepo refuses a default repo that is not one of the project's repos:
// a run in it would never get a push token for it (HERO-183).
func (d *RunDefaults) checkRepo(ctx context.Context, projectID bson.ObjectID, repo string) error {
	if d.routes == nil {
		return errx.Validation("default repos are not enabled on this hub")
	}
	names, err := tags.ProjectRepos(ctx, d.routes, projectID.Hex())
	if err != nil {
		return err
	}
	if slices.Contains(names, repo) {
		return nil
	}
	if len(names) == 0 {
		return errx.Validation("repo " + repo + " is not a repo of this project: the project has no repos yet")
	}
	return errx.Validation("repo " + repo + " is not a repo of this project; its repos: " + strings.Join(names, ", "))
}

// ProjectRepos lists each project's repos by project key, for the form's
// repo choice. A project whose repos cannot be listed fails the page: an
// empty choice would look like "no repos".
func (d *RunDefaults) ProjectRepos(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	if d.routes == nil {
		return out, nil
	}
	ps, err := d.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		names, err := tags.ProjectRepos(ctx, d.routes, p.ID.Hex())
		if err != nil {
			return nil, err
		}
		out[p.Key] = names
	}
	return out, nil
}

// DefaultRepo returns the default repo of a project, "" when off. The run
// service asks it when it queues a run of a task without a repo: tag.
func (d *RunDefaults) DefaultRepo(ctx context.Context, projectID bson.ObjectID) (string, error) {
	row, err := d.store.ForProject(ctx, projectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.DefaultRepo, nil
}

// AutoMergeEnabled reports whether the project opted in to auto-merge of its
// agent PRs (HERO-171). No row, or a row without the flag, is off.
func (d *RunDefaults) AutoMergeEnabled(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	row, err := d.store.ForProject(ctx, projectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return row.AutoMerge, nil
}
