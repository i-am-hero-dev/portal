package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/errx"
)

// TaskPRs opens and reads the pull requests of tasks as the GitHub App.
type TaskPRs struct{ App *AppClient }

var _ taskpr.GitHub = TaskPRs{}

// taskPR is a pull request with who opened it and its text.
type taskPR struct {
	PRInfo
	URL  string `json:"html_url"`
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (p *taskPR) opened(existed bool) taskpr.Opened {
	return taskpr.Opened{Number: p.Number, URL: p.URL, HeadSHA: p.Head.SHA, Base: p.Base.Ref, Existed: existed}
}

// Open implements taskpr.GitHub. The base is the default branch as GitHub has it
// now, and the head a branch of the repo itself.
func (g TaskPRs) Open(ctx context.Context, use *ghinstall.Use, repo string, d *taskpr.Draft) (taskpr.Opened, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return taskpr.Opened{}, errx.Validation("bad repo " + repo)
	}
	token, _, err := g.App.RepoToken(ctx, use, owner, name)
	if err != nil {
		return taskpr.Opened{}, err
	}
	base, _, err := g.App.DefaultBranch(ctx, token, owner, name)
	if err != nil {
		return taskpr.Opened{}, err
	}
	path := "/repos/" + owner + "/" + name
	status, err := g.App.call(ctx, http.MethodGet, path+"/git/ref/heads/"+d.Branch, "token "+token, nil, nil)
	if status == http.StatusNotFound {
		return taskpr.Opened{}, errx.Validation(fmt.Sprintf("%s has no branch %s: push it first", repo, d.Branch))
	}
	if err != nil {
		return taskpr.Opened{}, err
	}
	var pr taskPR
	req := map[string]string{"head": d.Branch, "base": base, "title": d.Title, "body": d.Body}
	status, err = g.App.call(ctx, http.MethodPost, path+"/pulls", "token "+token, req, &pr)
	if status == http.StatusUnprocessableEntity {
		// One is open already, or the branch has nothing new.
		return g.existing(ctx, token, owner, name, base, d, err)
	}
	if err != nil {
		return taskpr.Opened{}, err
	}
	return pr.opened(false), nil
}

// existing returns the open pull request of the branch when it is the task's own.
// refused is GitHub's answer to opening another.
func (g TaskPRs) existing(ctx context.Context, token, owner, name, base string, d *taskpr.Draft, refused error) (taskpr.Opened, error) {
	var open []taskPR
	path := "/repos/" + owner + "/" + name + "/pulls?state=open&per_page=100&head=" + url.QueryEscape(owner+":"+d.Branch)
	if _, err := g.App.callUpTo(ctx, prFilesMaxBytes, http.MethodGet, path, "token "+token, nil, &open); err != nil {
		return taskpr.Opened{}, err
	}
	i := slices.IndexFunc(open, func(p taskPR) bool {
		return p.Head.Ref == d.Branch && p.Base.Ref == base && strings.EqualFold(p.Head.Repo.FullName, owner+"/"+name)
	})
	if i < 0 {
		return taskpr.Opened{}, errx.Validation("GitHub opens no pull request from " + d.Branch + " into " + base + ": " + refused.Error())
	}
	pr := &open[i]
	own := slices.Contains(d.Recorded, pr.Number)
	if !own && strings.Contains(pr.Body, d.Mark) {
		login, err := g.App.login(ctx)
		if err != nil {
			return taskpr.Opened{}, err
		}
		own = strings.EqualFold(pr.User.Login, login)
	}
	if !own {
		return taskpr.Opened{}, errx.Conflict(fmt.Sprintf("PR #%d of %s is open already and iamhero did not open it: iamhero does not take it over and does not merge it. Close it and call open_pr again", pr.Number, d.Branch))
	}
	return pr.opened(true), nil
}

// login is the GitHub user that the App acts as. Nobody else can be it, so it says
// that iamhero opened a pull request.
func (a *AppClient) login(ctx context.Context) (string, error) {
	token, err := a.appJWT()
	if err != nil {
		return "", err
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if _, err := a.call(ctx, http.MethodGet, "/app", "Bearer "+token, nil, &app); err != nil {
		return "", err
	}
	if app.Slug == "" {
		return "", errors.New("github: the App has no name")
	}
	return app.Slug + "[bot]", nil
}

// Rules implements taskpr.GitHub with a token that can only read.
func (g TaskPRs) Rules(ctx context.Context, tenantID, repo string) (prpolicy.Policy, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return prpolicy.Policy{}, errx.Validation("bad repo " + repo)
	}
	token, _, err := g.App.ReadToken(ctx, ghinstall.PolicyRead(tenantID), owner, name)
	switch {
	case errors.Is(err, errAppPermission):
		return prpolicy.Policy{}, fmt.Errorf("%w: %w", taskpr.ErrNoPermission, err)
	case errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent):
		return prpolicy.Policy{}, fmt.Errorf("%w: %w", taskpr.ErrNotConnected, err)
	case err != nil:
		return prpolicy.Policy{}, err
	}
	return g.App.pullRequestRules(ctx, token, owner, name)
}
