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

// DefaultStore keeps the projects' run defaults (storage.DefaultStorage).
// Replace and Delete write only over the row as it was read, else they return
// storage.ErrDefaultChanged.
type DefaultStore interface {
	ForProject(ctx context.Context, projectID bson.ObjectID) (*model.RunDefault, error)
	List(ctx context.Context) ([]*model.RunDefault, error)
	Replace(ctx context.Context, d, old *model.RunDefault) error
	Delete(ctx context.Context, old *model.RunDefault) error
}

// OwnRunners lists the paired computers of the person behind the request.
type OwnRunners interface {
	List(ctx context.Context) ([]*model.Runner, error)
}

// RunDefaults manages projects' default run mode and machine (HERO-196).
type RunDefaults struct {
	store    DefaultStore
	projects Projects
	tasks    Tasks
	runners  OwnRunners
	// routes lists a project's repos for the default repo (HERO-183);
	// optional: without it a default repo cannot be set.
	routes tags.RouteLister
	audit  Auditor // optional: danger mode changes
	// repoChanged is optional, see OnRepoChange.
	repoChanged func(ctx context.Context, projectID bson.ObjectID)
	// mergeOn is optional, see OnAutoMerge.
	mergeOn func(ctx context.Context, projectID bson.ObjectID)
}

// OnAutoMerge sets what runs after defaults with auto-merge on were saved, also
// when it was on before: saving them again is how a person asks for another look.
func (d *RunDefaults) OnAutoMerge(f func(ctx context.Context, projectID bson.ObjectID)) {
	d.mergeOn = f
}

// OnRepoChange sets what runs after a project's default repo was set, changed
// or removed.
func (d *RunDefaults) OnRepoChange(f func(ctx context.Context, projectID bson.ObjectID)) {
	d.repoChanged = f
}

// SetRepoRoutes enables the default repo: it must be one of the project's repos.
func (d *RunDefaults) SetRepoRoutes(r tags.RouteLister) { d.routes = r }

// NewRunDefaults creates the service. runners is the runner service: a
// default machine must be one of the owner's paired runners.
func NewRunDefaults(store DefaultStore, projects Projects, tasks Tasks, runners OwnRunners) *RunDefaults {
	return &RunDefaults{store: store, projects: projects, tasks: tasks, runners: runners}
}

// Set stores the defaults of one project; all empty removes them.
func (d *RunDefaults) Set(ctx context.Context, in *DefaultsInput) error {
	projectKey, mode, runnerID, repo, pipeline := in.ProjectKey, in.Mode, in.RunnerID, in.Repo, in.Pipeline
	switch mode {
	case "", model.ModeTest, model.ModeAuto, model.ModeHandsOn:
	default:
		return errx.Validation("unknown run mode " + mode)
	}
	ps, err := d.projects.List(ctx)
	if err != nil {
		return err
	}
	checks, err := ParseRequiredChecks(in.RequiredChecks)
	if err != nil {
		return err
	}
	pipeline = strings.ToLower(strings.TrimSpace(pipeline))
	if pipeline != "" && !model.PipelineRe.MatchString(pipeline) {
		return errx.Validation(pipeline + " is not a pipeline name (name@vN, e.g. review@v1)")
	}
	if model.OnlyByHub(pipeline) {
		return errOnlyByHub
	}
	rules, err := model.ParseApprovalRules(in.ApprovalRules)
	if err != nil {
		return err
	}
	goalRules, err := model.ParseGoalRules(in.GoalRules)
	if err != nil {
		return err
	}
	row := &model.RunDefault{ApprovalRules: rules, GoalRules: goalRules, Pipeline: pipeline, RequiredChecks: checks, TenantID: tenant.MustGet(ctx), ProjectKey: projectKey, Mode: mode, AutoMerge: in.AutoMerge, ReviewEvery: in.ReviewEvery, Danger: in.Danger.Value == model.DangerOn, LendRepos: lowered(in.LendRepos)}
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
	return d.save(ctx, row, &in.Danger)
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

// List returns the tenant's defaults, each with the caller's own part. A row
// that holds only other members' parts is left out.
func (d *RunDefaults) List(ctx context.Context) ([]*model.RunDefault, error) {
	rows, err := d.store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*model.RunDefault, 0, len(rows))
	for _, r := range rows {
		if r = r.For(caller(ctx)); !r.Empty() {
			out = append(out, r)
		}
	}
	return out, nil
}

// ForTask returns the defaults of the task's project, nil when none.
func (d *RunDefaults) ForTask(ctx context.Context, taskID string) (*model.RunDefault, error) {
	t, err := d.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return d.ForProject(ctx, t.ProjectID)
}

// ForProject returns the defaults of a project, nil when none; the caller
// already holds the task, so its project is not looked up again.
func (d *RunDefaults) ForProject(ctx context.Context, projectID bson.ObjectID) (*model.RunDefault, error) {
	row, err := d.store.ForProject(ctx, projectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return nil, nil //nolint:nilnil // no defaults is a normal answer
	}
	if err != nil {
		return nil, err
	}
	return row.For(caller(ctx)), nil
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
