package service

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// AppGitHub is the iamhero GitHub App (internal/github AppClient).
type AppGitHub interface {
	RepoToken(ctx context.Context, tenantID, owner, name string) (string, time.Time, error)
	// ReadToken can only read the repo (mirror fetches, HERO-213).
	ReadToken(ctx context.Context, tenantID, owner, name string) (string, time.Time, error)
	OpenPR(ctx context.Context, token, owner, name, head, base, title, body string) (prNumber int, prURL string, err error)
}

// TaskLinks adds the PR to the task as a link of kind pr.
type TaskLinks interface {
	AddLink(ctx context.Context, taskID string, l taskmodel.Link) (*taskmodel.Task, error)
}

// TaskPRs lists the PRs GitHub reported for a task (delivery records,
// HERO-96) as "owner/name branch".
type TaskPRs interface {
	PRBranches(ctx context.Context, taskID bson.ObjectID) ([]string, error)
}

// SetTaskPRs lets the runs line drop a "needs PR" flag once the PR exists.
func (s *Runs) SetTaskPRs(p TaskPRs) { s.prs = p }

// SetDelivery enables branch delivery (HERO-170). Without it the runner
// can still deliver with its own gh, and records the outcome.
func (s *Runs) SetDelivery(app AppGitHub, links TaskLinks) { s.app, s.links = app, links }

// ownRun loads a run of the runner and checks repo belongs to it. Delivery
// happens after the work ended, so the run is exited (still live) at most.
func (s *Runs) ownRun(ctx context.Context, rn *model.Runner, runID, repo string) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return nil, err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) {
		return nil, runner.ErrRunNotFound
	}
	repo = strings.ToLower(repo) // run repos are stored lowercase (HERO-212)
	if !slices.Contains(r.Repos, repo) {
		return nil, errx.Forbidden("repo " + repo + " is not one of this run's repos")
	}
	return r, nil
}

// PushToken mints a one-hour App token for one repo of the runner's run.
func (s *Runs) PushToken(ctx context.Context, rn *model.Runner, runID, repo string) (string, time.Time, error) {
	return s.appToken(ctx, rn, runID, repo, true)
}

// PullToken is PushToken that can only read: a mirror fetch needs no more
// (HERO-213).
func (s *Runs) PullToken(ctx context.Context, rn *model.Runner, runID, repo string) (string, time.Time, error) {
	return s.appToken(ctx, rn, runID, repo, false)
}

func (s *Runs) appToken(ctx context.Context, rn *model.Runner, runID, repo string, write bool) (string, time.Time, error) {
	if s.app == nil {
		return "", time.Time{}, errx.Forbidden("the iamhero GitHub App is not configured on this hub")
	}
	r, err := s.ownRun(ctx, rn, runID, repo)
	if err != nil {
		return "", time.Time{}, err
	}
	// The repo may have left the project since the run started: no token then.
	if t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex()); err != nil {
		return "", time.Time{}, err
	} else if err := s.checkRepos(ctx, t, []string{repo}); err != nil {
		return "", time.Time{}, errx.Forbidden(err.Error())
	}
	owner, name, _ := strings.Cut(repo, "/")
	if !write {
		return s.app.ReadToken(ctx, rn.TenantID, owner, name)
	}
	return s.app.RepoToken(ctx, rn.TenantID, owner, name)
}

// OpenPR opens the run's branch as a PR by the App and records it.
func (s *Runs) OpenPR(ctx context.Context, rn *model.Runner, runID, repo, head, base string) (*model.Delivery, error) {
	if s.app == nil {
		return nil, errx.Forbidden("the iamhero GitHub App is not configured on this hub")
	}
	r, err := s.ownRun(ctx, rn, runID, repo)
	if err != nil {
		return nil, err
	}
	if head != "hero/"+r.TaskKey {
		return nil, errx.Validation("head must be the run's branch hero/" + r.TaskKey)
	}
	// The repo may have left the project since the run started: no write
	// token then, as in appToken (HERO-362).
	t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return nil, err
	}
	if err = s.checkRepos(ctx, t, []string{repo}); err != nil {
		return nil, errx.Forbidden(err.Error())
	}
	owner, name, _ := strings.Cut(repo, "/")
	tok, _, err := s.app.RepoToken(ctx, rn.TenantID, owner, name)
	if err != nil {
		return nil, err
	}
	body := fmt.Sprintf("Agent run of %s on %s.\n\nOpened by iamhero for the runner %s.", r.TaskKey, rn.Name, rn.Name)
	num, url, err := s.app.OpenPR(ctx, tok, owner, name, head, base, prTitle(r), body)
	if err != nil {
		return nil, fmt.Errorf("open PR: %w", err)
	}
	d := &model.Delivery{Repo: repo, Branch: head, By: "app:iamhero", PRURL: url, PRNumber: num}
	return d, s.record(ctx, rn, r, d)
}

// Deliver records what the runner did itself (gh PR, or the reason
// nothing worked).
func (s *Runs) Deliver(ctx context.Context, rn *model.Runner, runID string, d *model.Delivery) error {
	r, err := s.ownRun(ctx, rn, runID, d.Repo)
	if err != nil {
		return err
	}
	if d.Branch != "hero/"+r.TaskKey || len(d.By) > 60 || len(d.NeedsPR) > 300 || len(d.PRURL) > 300 {
		return runner.ErrBadRunReport
	}
	if d.PRURL != "" && !strings.HasPrefix(d.PRURL, "https://github.com/"+d.Repo+"/pull/") {
		return errx.Validation("PR URL must be a pull request of " + d.Repo)
	}
	return s.record(ctx, rn, r, d)
}

// record replaces the run's delivery for that repo and links the PR on
// the task. A failed link is logged: the run record already has the PR.
func (s *Runs) record(ctx context.Context, rn *model.Runner, r *model.Run, d *model.Delivery) error {
	d.At = s.timeFn()
	out := []model.Delivery{*d}
	for _, have := range r.Deliveries {
		if have.Repo != d.Repo {
			out = append(out, have)
		}
	}
	if _, err := s.cfg.Runs.UpdateByRunner(ctx, rn.TenantID, r.ID, rn.ID, bson.D{{Key: "deliveries", Value: out}}); err != nil {
		return err
	}
	s.changed(r)
	if d.PRURL != "" && s.links != nil {
		l := taskmodel.Link{Kind: "pr", Title: fmt.Sprintf("PR #%d %s", d.PRNumber, d.Repo), URL: d.PRURL, Note: "opened by " + d.By}
		if _, err := s.links.AddLink(ctx, r.TaskID.Hex(), l); err != nil {
			s.cfg.Log.Warn("link PR on task", zap.String("run", r.ID.Hex()), zap.Error(err))
		}
	}
	return nil
}

func prTitle(r *model.Run) string {
	if r.Title == "" {
		return r.TaskKey
	}
	return r.TaskKey + ": " + r.Title
}

// AppAccess checks by minting (and dropping) a repo token: the only way to
// learn whether the installation is bound and has the permissions.
func (s *Runs) AppAccess(ctx context.Context, rn *model.Runner, repo string) (ok bool, reason string) {
	if s.app == nil {
		return false, "the iamhero GitHub App is not configured on this hub"
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return false, "bad repo name"
	}
	if _, _, err := s.app.RepoToken(ctx, rn.TenantID, owner, name); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// prLinkRe is a GitHub pull request URL: owner, name.
var prLinkRe = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/pull/[0-9]+`)

// linkedPRs are the task's links to GitHub pull requests, as "owner/name *"
// (any branch). A PR added by hand clears a "needs PR" flag even when the
// App is not installed on the repo, so GitHub never reports it (HERO-170).
func linkedPRs(t *taskmodel.Task) []string {
	var out []string
	for i := range t.Links {
		if m := prLinkRe.FindStringSubmatch(t.Links[i].URL); m != nil {
			out = append(out, m[1]+"/"+m[2]+" *")
		}
	}
	return out
}
