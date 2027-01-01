package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Refresher reads the repo files from GitHub and stores the answers. Only the
// waiter builds one; Service, which answers requests, has no way to GitHub.
type Refresher struct {
	reads tasktier.Reads
	repos tasktier.ProjectRepos
	files tasktier.Files
	log   *zap.Logger
	now   func() time.Time
	// changed tells the open pages of the project; nil = nobody listens.
	changed func(ctx context.Context, tenantID string, projectID bson.ObjectID)
}

// RefresherConfig holds the dependencies of a Refresher.
type RefresherConfig struct {
	Repos  tasktier.ProjectRepos
	Reads  tasktier.Reads
	Files  tasktier.Files
	Logger *zap.Logger
	// Changed is called after a stored read says something else than the one
	// before; may be nil.
	Changed func(ctx context.Context, tenantID string, projectID bson.ObjectID)
	NowFunc func() time.Time // tests inject a clock; default utc.Now
}

// NewRefresher builds the refresher.
func NewRefresher(cfg RefresherConfig) (*Refresher, error) {
	if cfg.Reads == nil || cfg.Repos == nil || cfg.Files == nil || cfg.Logger == nil {
		return nil, errors.New("tasktier refresher: reads, repos, files and logger are required")
	}
	r := &Refresher{reads: cfg.Reads, repos: cfg.Repos, files: cfg.Files, log: cfg.Logger, changed: cfg.Changed, now: cfg.NowFunc}
	if r.now == nil {
		r.now = utc.Now
	}
	return r, nil
}

// RefreshRepo reads tier.yaml again for every given project and stores the
// answers. Each project is read as its own tenant, so the check that the
// GitHub App installation belongs to that tenant applies to each row: a tenant
// without access gets that as its row's problem, never what another one read.
//
// The error joins the reads that may work later; repeating the call is safe. A
// refusal that will not pass by itself is only in the row.
func (r *Refresher) RefreshRepo(ctx context.Context, uses []tasktier.RepoUse) error {
	var failed []error
	for _, u := range uses {
		if err := r.refreshUse(tenant.Set(ctx, u.TenantID), u); err != nil {
			failed = append(failed, fmt.Errorf("project %s: %w", u.ProjectID.Hex(), err))
		}
	}
	return errors.Join(failed...)
}

func (r *Refresher) refreshUse(ctx context.Context, u tasktier.RepoUse) error {
	old, err := r.reads.Get(ctx, u.ProjectID)
	if err != nil && !errors.Is(err, tasktier.ErrNotFound) {
		return fmt.Errorf("read tier file cache: %w", err)
	}
	// The list of uses can be minutes old. A project that got another repo since
	// has a refresh of its own, and its row must not be replaced by this one. A
	// change after this check is seen by Replace, which stores only over old.
	now, err := r.repos.ProjectRepo(ctx, u.ProjectID)
	if err != nil {
		return fmt.Errorf("project default repo: %w", err)
	}
	if now != u.Repo {
		return nil
	}
	known := old
	if old != nil && old.Repo != u.Repo { // of an earlier repo: replaced, not built on
		known = nil
	}
	row, readErr := r.refresh(ctx, u.ProjectID, u.Repo, known)
	stored, err := r.reads.Replace(ctx, old, row)
	if stored && r.changed != nil && !sameAnswer(known, row) {
		r.changed(ctx, u.TenantID, u.ProjectID)
	}
	switch {
	case err != nil:
		return fmt.Errorf("store tier file cache: %w", err)
	case readErr != nil && mayPass(readErr):
		return readErr
	case !stored:
		return errors.New("the stored read changed while GitHub was read")
	case readErr == nil && row.PushedSHA != "":
		return fmt.Errorf("GitHub does not show the pushed head %s yet", row.PushedSHA)
	}
	return nil
}

// sameAnswer: a page that showed a has nothing new to show from b.
func sameAnswer(a, b *tasktier.RepoRead) bool {
	return a != nil && a.State == b.State && a.Behind() == b.Behind() && a.Problem == b.Problem && slices.Equal(a.Issues, b.Issues) &&
		validVersion(a) == validVersion(b)
}

func validVersion(r *tasktier.RepoRead) string {
	if r.LastValid == nil {
		return ""
	}
	return r.LastValid.Version
}

// mayPass: the same read can succeed later. Domain errors (no access, a bad
// repo name) stay until somebody changes something; the rest is GitHub, the
// network or the database.
func mayPass(err error) bool {
	status := errx.HTTPStatus(err)
	return status >= http.StatusInternalServerError || status == http.StatusTooManyRequests
}

// pushGrace is how long a read that does not find the pushed head is taken for
// GitHub being behind its own webhook. After it the webhook is the old one.
const pushGrace = 5 * time.Minute

// notSeenYet: head is not the pushed one that old waits for, and it may still
// come.
func notSeenYet(old *tasktier.RepoRead, head string, now time.Time) bool {
	return old != nil && old.PushedSHA != "" && old.PushedSHA != head && now.Sub(old.PushedAt) < pushGrace
}

// refresh asks GitHub and folds the answer into the cache row. A failure to
// read never replaces a valid read: it only marks the row, so the last valid
// set stays in force as stale. The error is the failed read, already in the row.
func (r *Refresher) refresh(ctx context.Context, projectID bson.ObjectID, repo string, old *tasktier.RepoRead) (*tasktier.RepoRead, error) {
	now := r.now()
	row := &tasktier.RepoRead{TenantID: tenant.Get(ctx), ProjectID: projectID, Repo: repo, CheckedAt: now, AnsweredAt: now}
	var known string
	if old != nil {
		row.HeadSHA, row.LastValid, known = old.HeadSHA, old.LastValid, old.HeadSHA
		if old.State != tasktier.ReadOK && old.State != tasktier.ReadInvalid {
			known = "" // a missing or failed read has no content to reuse
		}
	}
	got, err := r.files.ReadTierFile(ctx, tenant.Get(ctx), repo, known)
	switch {
	case err != nil:
		row.State, row.Problem, row.AnsweredAt = tasktier.ReadError, err.Error(), time.Time{}
		age := zap.Skip() // of the last answer
		if old != nil {   // keep what we knew about the file
			row.Issues, row.AnsweredAt = old.Issues, old.AnsweredAt
			row.PushedSHA, row.PushedAt = old.PushedSHA, old.PushedAt // still to be read
			if !old.AnsweredAt.IsZero() {
				age = zap.Duration("row_age", now.Sub(old.AnsweredAt))
			}
			if old.State == tasktier.ReadMissing {
				// We already know there is no file: a GitHub hiccup must not
				// turn every project without a tier.yaml into "unavailable".
				row.State = tasktier.ReadMissing
			}
		}
		logctx.L(ctx, r.log).Warn("tier file read failed", zap.String("repo", repo), zap.Stringer("project", projectID), age, zap.Error(err))
	case got.Unchanged && old != nil:
		row.State, row.Issues, row.HeadSHA = old.State, old.Issues, got.HeadSHA
	case !got.Found:
		row.State, row.HeadSHA, row.LastValid = tasktier.ReadMissing, got.HeadSHA, nil
	default:
		row.HeadSHA = got.HeadSHA
		set, issues := tasktier.ParseYAML(got.Content)
		if len(issues) > 0 {
			row.State, row.Issues = tasktier.ReadInvalid, issues
			break
		}
		row.State = tasktier.ReadOK
		row.LastValid = &tasktier.ValidRead{Repo: repo, SHA: got.HeadSHA, Tiers: set, Version: set.Version(), ReadAt: now}
	}
	if err == nil && notSeenYet(old, got.HeadSHA, now) {
		row.PushedSHA, row.PushedAt = old.PushedSHA, old.PushedAt
	}
	return row, err
}
