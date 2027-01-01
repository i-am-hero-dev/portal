// Package taskpr opens the pull request of a task when the session that holds the
// task asks for it, and finds it when the task is handed over. The session pushes
// the branch itself; iamhero opens the pull request as its GitHub App and records
// that it did, which is what the auto-merge goes by.
package taskpr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Draft is a pull request to open: a branch of the repo itself into the default one.
type Draft struct {
	Branch, Title, Body string
	// Mark is a line of Body that only this task has.
	Mark string
	// Recorded are the numbers iamhero has on record as the task's own.
	Recorded []int
}

// Opened is the open pull request of the branch as GitHub has it.
type Opened struct {
	Number  int
	URL     string
	HeadSHA string
	Base    string
	// Existed: it was open already.
	Existed bool
}

// Pull is what a hand-over needs to know of a pull request.
type Pull struct {
	Open, Merged bool
	HeadSHA      string
	HeadRef      string
	// HeadRepo is the repo of the head branch, BaseRepo the one it goes into: those of
	// a pull request from a fork differ. A renamed repo has its new name in both.
	HeadRepo, BaseRepo string
	// Base is the branch it goes into, BaseSHA the commit of it that GitHub compares
	// with, and DefaultBranch the one of the repo.
	Base, BaseSHA, DefaultBranch string
	// Commits are the full ids GitHub lists; All is false when there may be more.
	Commits []string
	All     bool
}

// GitHub is the GitHub App.
type GitHub interface {
	// Open opens the pull request, or returns the one that is open for the branch
	// when it is the task's own: on record, or made by the App with the draft's
	// mark. A pull request that somebody else opened is an error.
	Open(ctx context.Context, use *ghinstall.Use, repo string, d *Draft) (Opened, error)
	// Rules is what the default branch of the repo says about pull requests. A repo
	// that the App may not read is ErrNotConnected or ErrNoPermission, never empty rules.
	Rules(ctx context.Context, tenantID, repo string) (prpolicy.Policy, error)
	// Pull reads a pull request; one that the repo does not have is neither open nor merged.
	Pull(ctx context.Context, tenantID, repo string, number int) (Pull, error)
	// Holds tells whether a commit, by its full or short id, is one that the pull
	// request brings, also when GitHub does not list it.
	Holds(ctx context.Context, tenantID, repo string, p *Pull, sha string) (bool, error)
	// Made is when the commit of the repo was made, zero when the repo does not have it
	// or the App may not read the repo.
	Made(ctx context.Context, tenantID, repo, sha string) (time.Time, error)
}

// Links adds a link to a task.
type Links interface {
	AddLink(ctx context.Context, taskID string, l taskmodel.Link) (*taskmodel.Task, error)
}

// Service opens and finds the pull requests of tasks. ctx carries the tenant.
type Service struct {
	GitHub  GitHub
	Records delivery.Storage
	// Policies remembers which repos asked for pull requests.
	Policies Policies
	Projects Projects
	// Runs are the pull requests that runs of a task recorded.
	Runs automerge.Runs
	// Repos are the confirmed repos of a project, lowercase owner/name.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Links Links
	// Judge has the auto-merge look at the pull request; nil where nothing is merged.
	Judge automerge.Again
	// Labels puts the tier labels on the pull request; nil without Temporal.
	Labels delivery.LabelLooks
	Log    *zap.Logger
}

// Open opens the pull request of the task's branch in repo, or returns the one it
// opened before: after an answer that got lost, or a record that was not saved, the
// same call puts it right. The caller has checked that who asks holds the task.
func (s *Service) Open(ctx context.Context, t *taskmodel.Task, repo string) (Opened, error) {
	repo = strings.ToLower(strings.TrimSpace(repo))
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return Opened{}, err
	}
	if !slices.Contains(repos, repo) {
		return Opened{}, errx.Validation(fmt.Sprintf("%q is not a confirmed repo of the task's project: name one as owner/name (list_project_repos)", repo))
	}
	known, err := s.recorded(ctx, t)
	if err != nil {
		return Opened{}, err
	}
	if err = s.noteAsks(ctx, repo); err != nil {
		return Opened{}, err
	}
	tenantID := tenant.MustGet(ctx)
	mark := "<!-- iamhero:task:" + t.ID.Hex() + " -->"
	d := &Draft{Branch: taskkey.Branch(t.Key), Title: t.Key + ": " + t.Title, Mark: mark,
		Body: "The work of " + t.Key + ".\n\nOpened by iamhero for the session that works on the task.\n\n" + mark}
	for i := range known {
		if known[i].Repo == repo {
			d.Recorded = append(d.Recorded, known[i].Number)
		}
	}
	pr, err := s.GitHub.Open(ctx, &ghinstall.Use{TenantID: tenantID, PersonID: actor.OwnerOr(ctx, tenantID), ProjectID: t.ProjectID}, repo, d)
	if err != nil {
		return Opened{}, err
	}
	ctx = context.WithoutCancel(ctx) // it is on GitHub: a caller that hung up must not lose the record
	own := &model.OpenedPR{Repo: repo, Number: pr.Number, URL: pr.URL, By: actor.FromContext(ctx, tenantID).ID, At: utc.Now()}
	if !slices.Contains(d.Recorded, pr.Number) {
		of := &model.Delivery{TaskID: t.ID, TaskKey: t.Key, ProjectID: t.ProjectID}
		if _, _, err = delivery.Change(ctx, s.Records, of, func(rec *model.Delivery) bool { return rec.AddOpened(own) }); err != nil {
			return Opened{}, fmt.Errorf("PR #%d is open but could not be recorded, call open_pr again: %w", pr.Number, err)
		}
	}
	s.after(ctx, t, own, pr.HeadSHA)
	return pr, nil
}

// after links the pull request on the task and has it judged: its checks may have
// ended before it was on record, and nothing else would look at it then.
func (s *Service) after(ctx context.Context, t *taskmodel.Task, pr *model.OpenedPR, head string) {
	log := logctx.L(ctx, s.Log).With(zap.String("task", t.Key), zap.Int("pr", pr.Number))
	link := taskmodel.Link{Kind: "pr", Title: fmt.Sprintf("PR #%d %s", pr.Number, pr.Repo), URL: pr.URL, Note: "opened by iamhero"}
	if _, err := s.Links.AddLink(ctx, t.ID.Hex(), link); err != nil {
		log.Warn("the pull request is not linked on its task", zap.Error(err))
	}
	if s.Labels != nil {
		if err := s.Labels.Look(ctx, tenant.MustGet(ctx), t.ID); err != nil {
			log.Warn("the pull request has no tier labels yet: its next event does it", zap.Error(err))
		}
	}
	if s.Judge == nil {
		return
	}
	req := delivery.AutoMergeRequest{TenantID: tenant.MustGet(ctx), ProjectID: t.ProjectID, TaskID: t.ID, TaskKey: t.Key, Repo: pr.Repo, PR: pr.Number, SHA: head}
	if err := s.Judge.Again(ctx, req); err != nil {
		log.Warn("the pull request is not judged after it was opened: its next check or verdict does it", zap.Error(err))
	}
}

// recorded are the pull requests that iamhero or a run of the task opened, with
// their repos in small letters, the newest last.
func (s *Service) recorded(ctx context.Context, t *taskmodel.Task) ([]automerge.RunPR, error) {
	out, err := s.Runs.PRs(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	out = slices.Clone(out)
	for i := range out {
		out[i].Repo = strings.ToLower(out[i].Repo)
	}
	rec, err := s.Records.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the delivery record: %w", err)
	}
	return append(out, automerge.OpenedPRs(rec)...), nil
}
