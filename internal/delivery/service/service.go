// Package service turns GitHub App events into delivery records (HERO-99).
// A repo is matched to projects by their git_remote rules (HERO-90), task
// keys are read from branch names and commit messages.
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

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/ghinstall"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// RepoRoutes finds the projects (of any tenant) that list a repo.
type RepoRoutes interface {
	RoutesByRemote(ctx context.Context, remote string) ([]eventmodel.Route, error)
}

// Installations says which tenants own a GitHub App installation (HERO-116).
type Installations interface {
	Tenants(ctx context.Context, installationID int64) ([]string, error)
	// SharesIssues says whether all members of a shared tenant may read the
	// repo's new issues; u.PersonID is who added the repo to the project.
	SharesIssues(ctx context.Context, installationID int64, repo string, u *ghinstall.Use) (bool, error)
}

// Tasks finds a task by key in the tenant of ctx.
type Tasks interface {
	FindByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// Config holds the dependencies.
type Config struct {
	Storage  delivery.Storage
	Routes   RepoRoutes
	Tasks    Tasks
	Installs Installations
	Inbox    Inbox // optional: new issues go to the inbox (HERO-96)
	// Tenants and Projects decide whose inbox takes a repo; required with Inbox.
	Tenants  Tenants
	Projects Projects
	// CI is optional: check runs become @ci scenario results (HERO-144).
	CI delivery.CIRecorder
	// CIApps are the GitHub App ids whose check runs count as @ci evidence
	// (HERO-263); empty means GitHub Actions only.
	CIApps []int64
	// Publisher is optional: when set, a saved record is announced on the
	// live stream so an open task page refreshes its Delivery line.
	Publisher event.Publisher
	Logger    *zap.Logger
	Clock     func() time.Time // nil means utc.Now
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	switch {
	case c.Storage == nil:
		return errors.New("delivery: storage is required")
	case c.Routes == nil:
		return errors.New("delivery: routes are required")
	case c.Tasks == nil:
		return errors.New("delivery: tasks are required")
	case c.Installs == nil:
		return errors.New("delivery: installations are required")
	case c.Inbox != nil && (c.Tenants == nil || c.Projects == nil):
		return errors.New("delivery: the inbox needs tenants and projects")
	case c.Logger == nil:
		return errors.New("delivery: logger is required")
	}
	return nil
}

// Service records deliveries.
type Service struct {
	cfg Config
	now func() time.Time
	// autoMerge is optional: a completed check run on an agent PR's head
	// starts the auto-merge flow (HERO-171). It is set by SetAutoMerge, not
	// by Config, because the project setting lives in the runner domain,
	// which is wired after this service.
	autoMerge delivery.AutoMergeTrigger
	checkLog  delivery.CheckLog // optional
	// mergedCommits is optional and set like autoMerge.
	liveHeads     delivery.LiveHeads // optional, see SetLiveHeads
	prHeads       delivery.PRHeads   // optional, see SetPRHeads
	mergedCommits delivery.MergedCommits
	pushedWork    delivery.PushedWork // optional, see SetPushedWork
	mergeLooks    delivery.MergeLooks // optional, see SetMergeLooks
	prTasks       delivery.PRTasks    // optional, see SetPRTasks
	labels        delivery.LabelLooks // optional, see SetLabelLooks
	wentLive      WentLive            // optional, see SetWentLive
	baseMoves     delivery.BaseMoves  // optional, see SetBaseMoves
	ciResults     delivery.CIResults  // optional, see SetCIResults
}

// New validates cfg and creates the service.
func New(cfg Config) (*Service, error) { //nolint:gocritic // a config is passed by value everywhere in this repo; CIApps (HERO-263) tipped it over the size limit
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &Service{cfg: cfg, now: now}, nil
}

// SetAutoMerge enables the auto-merge trigger (HERO-171). Call it at
// startup, before the webhook serves.
func (s *Service) SetAutoMerge(t delivery.AutoMergeTrigger) { s.autoMerge = t }

// SetMergedCommits has the commits of merged pull requests read by m; call it
// before the webhook is served.
func (s *Service) SetMergedCommits(m delivery.MergedCommits) { s.mergedCommits = m }

// SetMergeLooks has l look at a task whose pull requests are all merged; call it
// before the webhook is served.
func (s *Service) SetMergeLooks(l delivery.MergeLooks) { s.mergeLooks = l }

// SetPRTasks has r find the tasks that have a commit in a pull request; call it before
// the webhook is served.
func (s *Service) SetPRTasks(r delivery.PRTasks) { s.prTasks = r }

// WentLive is told that production has every merge of a task, and since when. It
// can be told of the same release again. ctx carries the tenant.
type WentLive func(ctx context.Context, taskID bson.ObjectID, since time.Time) error

// SetWentLive sets who is told; call it before the deploy marker is served.
func (s *Service) SetWentLive(f WentLive) { s.wentLive = f }

// SetLiveHeads has h read the last commits of the task's own pull requests after an
// event of them; call it before the webhook is served.
func (s *Service) SetLiveHeads(h delivery.LiveHeads) { s.liveHeads = h }

// SetCIResults has r read how the check of a pull request ended; call it before the
// webhook is served.
func (s *Service) SetCIResults(r delivery.CIResults) { s.ciResults = r }

// SetCheckLog hands finished checks to l too; call it before the webhook is served.
func (s *Service) SetCheckLog(l delivery.CheckLog) { s.checkLog = l }

// Get returns the task's record (ErrNotFound when nothing was seen yet).
func (s *Service) Get(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error) {
	return s.cfg.Storage.Find(ctx, taskID)
}

// target is one project that lists the repo, in its tenant's context.
type target struct {
	ctx   context.Context
	route *eventmodel.Route
}

// targets resolves "owner/name" to the projects that list the repo, kept
// only for tenants bound to the installation that sent the event: a
// git_remote rule alone is not proof of owning the repo (HERO-116).
func (s *Service) targets(ctx context.Context, installation int64, repo string) ([]target, error) {
	owners, err := s.cfg.Installs.Tenants(ctx, installation)
	if err != nil {
		return nil, fmt.Errorf("installation tenants: %w", err)
	}
	if len(owners) == 0 {
		logctx.L(ctx, s.cfg.Logger).Info("delivery: installation not bound to a tenant, event skipped",
			zap.Int64("installation", installation), zap.String("repo", repo))
		return nil, nil
	}
	routes, err := s.cfg.Routes.RoutesByRemote(ctx, eventmodel.NormalizeRemote("https://github.com/"+repo))
	if err != nil {
		return nil, err
	}
	out := make([]target, 0, len(routes))
	for i := range routes {
		if slices.Contains(owners, routes[i].TenantID) {
			out = append(out, target{ctx: tenant.Set(ctx, routes[i].TenantID), route: &routes[i]})
		}
	}
	return out, nil
}

// branchName strips refs/heads/; tags and other refs give "".
func branchName(ref string) string {
	if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return b
	}
	return ""
}

// firstLine is a commit title.
func firstLine(msg string) string {
	title, _, _ := strings.Cut(msg, "\n")
	return strings.TrimSpace(title)
}

// ByTasks returns the records of the given tasks keyed by task ID, with one
// storage query. Tasks without a record are absent from the map. The caller
// has already loaded the tasks through the scoped task service; records are
// tenant-scoped by the storage.
func (s *Service) ByTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]*model.Delivery, error) {
	recs, err := s.cfg.Storage.ByTasks(ctx, taskIDs)
	if err != nil {
		return nil, fmt.Errorf("deliveries by tasks: %w", err)
	}
	out := make(map[bson.ObjectID]*model.Delivery, len(recs))
	for i := range recs {
		out[recs[i].TaskID] = &recs[i]
	}
	return out, nil
}
