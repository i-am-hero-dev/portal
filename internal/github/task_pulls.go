package github

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// readToken is a token that reads the commits and pull requests of one repo.
func (g TaskPRs) readToken(ctx context.Context, tenantID, repo string) (token, owner, name string, err error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", "", "", errx.Validation("bad repo " + repo)
	}
	token, _, err = g.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read", "pull_requests": "read"})
	return token, owner, name, err
}

// Pull implements taskpr.GitHub.
func (g TaskPRs) Pull(ctx context.Context, tenantID, repo string, number int) (taskpr.Pull, error) {
	token, owner, name, err := g.readToken(ctx, tenantID, repo)
	if err != nil {
		return taskpr.Pull{}, err
	}
	pr, err := g.App.GetPR(ctx, token, owner, name, number)
	if errors.Is(err, errNoPR) {
		return taskpr.Pull{}, nil
	}
	if err != nil {
		return taskpr.Pull{}, err
	}
	out := taskpr.Pull{
		Open: pr.State == "open", Merged: pr.Merged, HeadSHA: pr.Head.SHA, HeadRef: pr.Head.Ref, HeadRepo: pr.Head.Repo.FullName, BaseRepo: pr.Base.Repo.FullName,
		Base: pr.Base.Ref, BaseSHA: pr.Base.SHA, DefaultBranch: pr.Base.Repo.DefaultBranch,
	}
	if !out.Open && !out.Merged {
		return out, nil
	}
	commits, err := g.App.ListPRCommits(ctx, token, owner, name, number)
	if err != nil {
		return taskpr.Pull{}, err
	}
	for i := range commits {
		out.Commits = append(out.Commits, commits[i].SHA)
	}
	if out.Merged && pr.MergeCommitSHA != "" {
		out.Commits = append(out.Commits, pr.MergeCommitSHA)
	}
	out.All = len(commits) < automerge.MaxPRCommits
	return out, nil
}

// Made implements taskpr.GitHub.
func (g TaskPRs) Made(ctx context.Context, tenantID, repo, sha string) (time.Time, error) {
	token, owner, name, err := g.readToken(ctx, tenantID, repo)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	c, err := CommitFinder(g).read(ctx, token, "/repos/"+owner+"/"+name+"/commits/", sha)
	if errors.Is(err, reaction.ErrNoCommit) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return c.Commit.Committer.Date, nil
}

// Holds implements taskpr.GitHub: the head is built on the commit and the base is not.
// The base of an open one is the default branch as it is now: GitHub notes a new base
// commit only sometimes.
func (g TaskPRs) Holds(ctx context.Context, tenantID, repo string, p *taskpr.Pull, sha string) (bool, error) {
	if !anySHA.MatchString(sha) {
		return false, errx.Validation("bad commit sha")
	}
	token, owner, name, err := g.readToken(ctx, tenantID, repo)
	if err != nil {
		return false, err
	}
	c, err := CommitFinder(g).read(ctx, token, "/repos/"+owner+"/"+name+"/commits/", sha)
	if errors.Is(err, reaction.ErrNoCommit) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	full := c.SHA
	in, err := g.App.builtOn(ctx, token, owner, name, full, p.HeadSHA)
	if err != nil || !in {
		return false, err
	}
	base := p.BaseSHA
	if p.Open {
		if base, err = g.App.DefaultBranchHead(ctx, token, owner, name); err != nil {
			return false, err
		}
	}
	old, err := g.App.builtOn(ctx, token, owner, name, full, base)
	return err == nil && !old, err
}

// builtOn reports whether head is the commit or has it in its history.
func (a *AppClient) builtOn(ctx context.Context, token, owner, name, commit, head string) (bool, error) {
	if !gitsha.Full(commit) || !gitsha.Full(head) {
		return false, errx.Validation("bad commit sha")
	}
	var out struct {
		Status string `json:"status"`
	}
	path := "/repos/" + owner + "/" + name + "/compare/" + commit + "..." + head + "?per_page=1"
	status, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+token, nil, &out)
	if status == http.StatusNotFound {
		return false, nil // they have no commit in common
	}
	if err != nil {
		return false, err
	}
	return out.Status == "ahead" || out.Status == "identical", nil
}
