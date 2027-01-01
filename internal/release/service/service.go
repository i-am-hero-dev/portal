// Package service answers which commit of a project may ship, from stored data
// only: the waiter reads GitHub (internal/release/refresh).
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/reponame"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Tasks finds the id, the key and the project of tasks.
type Tasks interface {
	NamesByKeys(ctx context.Context, keys []string) ([]*taskmodel.Task, error)
	NamesByIDs(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error)
	// FindChecks are the tasks that check this one: the open ones, and of the closed ones
	// so many.
	FindChecks(ctx context.Context, taskID bson.ObjectID, closed int) ([]*taskmodel.Task, error)
}

// Verdicts reads the review verdicts of tasks.
type Verdicts interface {
	Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
	// CommitVerdicts are those about a commit alone, which say nothing about the task.
	CommitVerdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
	// ReviewedAt are the tasks with a verdict given since then about one of these
	// commits (full shas).
	ReviewedAt(ctx context.Context, shas []string, since time.Time) ([]bson.ObjectID, error)
	// LastHandOver is the newest report that handed the task over for review and
	// named commits, else the newest that named none, nil when there is none.
	LastHandOver(ctx context.Context, taskID bson.ObjectID) (*taskmodel.Comment, error)
	// HandedOver are all reports that handed one of the tasks over, with their commits.
	HandedOver(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
}

// Deliveries finds the records that hold a commit, or the record of a task
// (delivery.ErrNotFound when it has none).
type Deliveries interface {
	Find(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	WithHead(ctx context.Context, sha string) ([]deliverymodel.Delivery, error)
	HoldingAny(ctx context.Context, shas []string) ([]deliverymodel.Delivery, error)
	WithCommits(ctx context.Context, shas []string) ([]deliverymodel.Delivery, error)
	// PullsWithCommits and PullsByTasks read only the pull requests of the records.
	PullsWithCommits(ctx context.Context, shas []string) ([]deliverymodel.Delivery, error)
	PullsByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]deliverymodel.Delivery, error)
	// WithOpenPRs are the project's records that have an open pull request.
	WithOpenPRs(ctx context.Context, projectID bson.ObjectID) ([]deliverymodel.Delivery, error)
	// DeployedRepos are those of repos that came to production at least once.
	DeployedRepos(ctx context.Context, projectID bson.ObjectID, repos []string) ([]string, error)
	// DeployedAs are the tasks whose latest release to env was sha; only the keys.
	DeployedAs(ctx context.Context, projectID bson.ObjectID, env, sha string) ([]deliverymodel.Delivery, error)
}

// RepoUses lists the projects of ctx's tenant with the repo of each.
type RepoUses interface {
	ListTenant(ctx context.Context) ([]tasktier.RepoUse, error)
}

// Config holds the dependencies.
type Config struct {
	Lines      release.Lines
	All        release.AllLines
	Marks      release.Marks
	Tasks      Tasks
	Verdicts   Verdicts
	Deliveries Deliveries
	Uses       RepoUses
	// Repos lists the confirmed repos of a project, lower-case owner/name.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// Steps keeps how checks and deploys ended; nil = they are not kept.
	Steps release.Steps
	// Refresh starts the background read of a repo; nil = nothing runs it.
	Refresh func(ctx context.Context, repo string) error
	// RefreshLater is Refresh for a request that a person waits for: it returns at
	// once and logs a failure itself. nil = Refresh.
	RefreshLater func(ctx context.Context, repo string)
	// ReadLog starts the background read of the log of a failed job; nil = none is read.
	ReadLog func(ctx context.Context, in *release.JobLog) error
	// Changed wakes the open pages of a project; nil = nobody listens.
	Changed func(ctx context.Context, tenantID string, projectID bson.ObjectID)
	Logger  *zap.Logger
}

// Validate checks the dependencies.
func (c *Config) Validate() error {
	if c.Lines == nil || c.All == nil || c.Marks == nil || c.Tasks == nil || c.Verdicts == nil || c.Deliveries == nil || c.Uses == nil || c.Repos == nil || c.Logger == nil {
		return errors.New("release: every dependency but Steps, Refresh, ReadLog and Changed is required")
	}
	return nil
}

// Service is the release service.
type Service struct {
	cfg     Config
	running string // owner/name@sha this server is built from, "" = not known
	now     func() time.Time
}

// New creates the service. running is the build this server runs, as
// version.Source has it; "" = not known.
func New(cfg *Config, running string) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Service{cfg: *cfg, running: running, now: utc.Now}, nil
}

// Candidate computes the answer for a project of ctx's tenant.
func (s *Service) Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error) {
	f, err := s.facts(ctx, projectID)
	if errors.Is(err, release.ErrNotFound) {
		return &release.State{Answer: release.Judge(&release.Facts{})}, nil
	}
	if err != nil {
		return nil, err
	}
	return s.state(ctx, projectID, f)
}

// facts reads what the answer rests on.
func (s *Service) facts(ctx context.Context, projectID bson.ObjectID) (*release.Facts, error) {
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	f := &release.Facts{Line: l, Checks: l.Checks}
	if len(l.Commits) > 0 {
		tasks, perr := s.pulls(ctx, f)
		if perr != nil {
			return nil, perr
		}
		if f.Verdicts, err = s.verdicts(ctx, tasks); err != nil {
			return nil, err
		}
		if err = s.answerElsewhere(ctx, f, tasks); err != nil {
			return nil, err
		}
		if f.Marks, err = s.cfg.Marks.Open(ctx, projectID, l.SHAs()); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// state judges the facts.
func (s *Service) state(ctx context.Context, projectID bson.ObjectID, f *release.Facts) (*release.State, error) {
	l := f.Line
	tag, check, err := s.lastTag(ctx, l)
	if err != nil {
		return nil, err
	}
	deploy, err := s.lastStep(ctx, projectID, model.StepDeploy)
	if err != nil {
		return nil, err
	}
	a, standings := release.Decide(f)
	backs := slices.DeleteFunc(slices.Clone(f.Verdicts), func(v release.Verdict) bool { return v.OK })
	return &release.State{Line: l, Answer: a, Marks: f.Marks, Merges: f.Merges, Standings: standings, Backs: backs, Tag: tag, Deploy: deploy, DeployCheck: check}, nil
}

// Deployed records that sha of repo is on production, for the projects of ctx's
// tenant (and of the caller's areas) whose repo it is, and says how many.
func (s *Service) Deployed(ctx context.Context, repo, sha string) (int, error) {
	return s.production(ctx, repo, sha, func(bson.ObjectID) error { return nil })
}

// production stores what runs, for each project after first did its part.
func (s *Service) production(ctx context.Context, repo, sha string, first func(projectID bson.ObjectID) error) (int, error) {
	repo = strings.ToLower(strings.TrimSpace(repo))
	if !reponame.Valid(repo) || !gitsha.Full(sha) {
		return 0, errx.Validation("repo must be owner/name and sha a full commit sha")
	}
	if own, _, _ := strings.Cut(s.running, "@"); own == repo && s.running != repo+"@"+sha {
		logctx.L(ctx, s.cfg.Logger).Warn("release: production commit refused", zap.String("repo", repo), zap.String("sha", sha), zap.String("running", s.running))
		return 0, release.ErrNotRunning
	}
	uses, err := s.cfg.Uses.ListTenant(ctx)
	if err != nil {
		return 0, fmt.Errorf("projects of %s: %w", repo, err)
	}
	stored := 0
	for _, u := range uses {
		if u.Repo != repo || !inAreas(ctx, u.ProjectID) {
			continue
		}
		if err = first(u.ProjectID); err != nil {
			return stored, err
		}
		if err = s.cfg.Lines.SetProduction(ctx, u.ProjectID, repo, sha, s.now()); err != nil {
			return stored, err
		}
		s.changed(ctx, u.ProjectID)
		stored++
	}
	logctx.L(ctx, s.cfg.Logger).Info("release: production commit", zap.String("repo", repo), zap.String("sha", sha), zap.Int("projects", stored))
	if stored > 0 {
		s.refresh(ctx, repo)
	}
	return stored, nil
}

func (s *Service) changed(ctx context.Context, projectID bson.ObjectID) {
	if s.cfg.Changed != nil {
		s.cfg.Changed(ctx, tenant.Get(ctx), projectID)
	}
}

// refresh starts the background read. A failure is only logged: the hourly read
// catches up.
func (s *Service) refresh(ctx context.Context, repo string) {
	if s.cfg.Refresh == nil {
		return
	}
	if err := s.cfg.Refresh(ctx, repo); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("release: branch read not started", zap.String("repo", repo), zap.Error(err))
	}
}
