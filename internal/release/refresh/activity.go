package refresh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Projects names a project of ctx's tenant.
type Projects interface {
	ProjectKey(ctx context.Context, projectID bson.ObjectID) (string, error)
}

// Heads finds the pull requests that made the commits of a line.
type Heads interface {
	PullHeads(ctx context.Context, l *model.Line) (map[string]string, error)
}

// rateLimited is a refusal of GitHub that says how long to wait.
type rateLimited interface {
	error
	RetryAfter() time.Duration
}

// Activity reads branches. Its steps can be repeated.
type Activity struct {
	Lines    release.Lines
	All      release.AllLines
	GitHub   release.GitHub
	Projects Projects
	Heads    Heads
	// Start is Starter.Start.
	Start func(ctx context.Context, repo string) error
	// Changed wakes the open pages of a project; nil = nobody listens.
	Changed func(ctx context.Context, tenantID string, projectID bson.ObjectID)
	// Tags tags what may ship; nil = never.
	Tags *Tags
	// Tests starts the tests that a commit still lacks; nil = never.
	Tests *Tests
	// Logs opens the logs of failed jobs, Steps keeps what failed in them.
	Logs  release.JobLogs
	Steps release.Steps
	Log   *zap.Logger
}

// Read reads the default branch of repo for every project that releases it. One
// project that fails does not hold up the others.
func (a *Activity) Read(ctx context.Context, repo string) error {
	lines, err := a.All.OfRepo(ctx, repo)
	if err != nil {
		return err
	}
	var failed []error
	started := false // GitHub lists a new run a moment later
	for i := range lines {
		l := &lines[i]
		if l.Production == "" {
			continue
		}
		tctx := tenant.Set(ctx, l.TenantID)
		log := logctx.L(ctx, a.Log).With(zap.String("repo", repo), zap.String("project_id", l.ProjectID.Hex()))
		if err = a.readOne(tctx, l); err != nil {
			log.Warn("branch not read for the release candidate", zap.Error(err))
			if serr := a.Lines.SaveProblem(tctx, l.ProjectID, problem(err)); serr != nil {
				err = errors.Join(err, serr)
			}
			// Without access, or without the project, every attempt ends the same;
			// the hourly run looks again.
			if !errors.Is(err, release.ErrNoAccess) && errx.HTTPStatus(err) != http.StatusNotFound {
				failed = append(failed, err)
			}
		} else {
			log.Info("branch read for the release candidate", zap.Int("commits", l.Total), zap.String("head", l.Head))
			a.tagCandidate(tctx, l)
			started = started || a.startTests(tctx, l)
		}
		if a.Changed != nil {
			a.Changed(ctx, l.TenantID, l.ProjectID)
		}
	}
	return retryLater(errors.Join(failed...))
}

func (a *Activity) readOne(ctx context.Context, l *model.Line) error {
	key, err := a.Projects.ProjectKey(ctx, l.ProjectID)
	if err != nil {
		return fmt.Errorf("project of a release line: %w", err)
	}
	repo, err := a.GitHub.Open(ctx, l.TenantID, l.ProjectID, l.Repo)
	if err != nil {
		return err
	}
	b, err := repo.Since(ctx, l.Production, model.MaxCommits)
	if err != nil {
		return err
	}
	l.Base, l.Branch, l.Head, l.Total, l.Commits, l.ReadAt = l.Production, b.Name, b.Head, b.Total, nil, utc.Now()
	if _, err = a.All.AddHead(ctx, l.Repo, b.Head); err != nil {
		return err
	}
	l.Heads = append(l.Heads, b.Head)
	l.OffBranch = !b.Known
	if b.Known && b.Total <= model.MaxCommits {
		commits, ok := model.Arrange(commitsOf(b, key), l.Base, b.Head)
		if l.OffBranch = !ok; ok {
			if err = a.readMerges(ctx, repo, l, commits); err != nil {
				return err
			}
			if err = a.readTexts(ctx, repo, l, commits); err != nil {
				return err
			}
			if err = a.readChecks(ctx, repo, l, commits); err != nil {
				return err
			}
			l.Commits = commits
		}
	}
	if err = a.readShipped(ctx, repo, l); err != nil {
		return err
	}
	return a.Lines.SaveRead(ctx, l)
}

func commitsOf(b *release.Branch, projectKey string) []model.Commit {
	out := make([]model.Commit, 0, len(b.Commits))
	for i := range b.Commits {
		c := &b.Commits[i]
		title, _, _ := strings.Cut(c.Message, "\n")
		out = append(out, model.Commit{SHA: c.SHA, Title: strings.TrimSpace(title), URL: c.URL, At: c.At, Parents: c.Parents, Keys: taskkey.OfMessage(c.Message, projectKey)})
	}
	return out
}

// problem is what the page and the agents see of a failed read.
func problem(err error) string {
	if errors.Is(err, release.ErrNoAccess) {
		return "the iamhero GitHub App cannot read this repo"
	}
	return "GitHub could not be read; iamhero tries again"
}

// retryLater waits as long as GitHub said: asking earlier only prolongs a limit.
func retryLater(err error) error {
	var limited rateLimited
	if errors.As(err, &limited) {
		return temporal.NewApplicationErrorWithOptions(err.Error(), "RateLimited",
			temporal.ApplicationErrorOptions{NextRetryDelay: limited.RetryAfter()})
	}
	return err
}

// StartAll starts a read of every repo that is released.
func (a *Activity) StartAll(ctx context.Context) error {
	repos, err := a.All.Repos(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, repo := range repos {
		if err = a.Start(ctx, repo); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}
