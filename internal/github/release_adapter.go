package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// ReleaseAPI reads a repo's default branch for the release candidate.
type ReleaseAPI struct {
	App *AppClient
	// CIApps are the GitHub App ids whose check runs count; empty = GitHub
	// Actions only, as everywhere else: anybody with a token can create a check
	// run of any name.
	CIApps []int64
}

var _ release.GitHub = ReleaseAPI{}

// Open implements release.GitHub.
func (r ReleaseAPI) Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (release.Repo, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := r.App.BranchReadToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, release.ErrNoAccess.Wrap(err)
	}
	if err != nil {
		return nil, err
	}
	apps := r.CIApps
	if len(apps) == 0 {
		apps = []int64{automerge.GitHubActionsAppID}
	}
	return releaseRepo{app: r.App, token: tok, owner: owner, name: name, apps: apps}, nil
}

type releaseRepo struct {
	app                *AppClient
	token, owner, name string
	apps               []int64
}

// Since implements release.Repo.
func (r releaseRepo) Since(ctx context.Context, base string, limit int) (*release.Branch, error) {
	branch, head, err := r.app.DefaultBranch(ctx, r.token, r.owner, r.name)
	if err != nil {
		return nil, err
	}
	commits, total, known, err := r.app.CommitsBetween(ctx, r.token, r.owner, r.name, base, head, limit)
	if err != nil {
		return nil, err
	}
	out := &release.Branch{Name: branch, Head: head, Known: known, Total: total}
	for i := range commits {
		c := &commits[i]
		bc := release.BranchCommit{SHA: c.SHA, Message: c.Commit.Message, URL: c.URL, At: c.Commit.Committer.Date}
		for _, p := range c.Parents {
			bc.Parents = append(bc.Parents, p.SHA)
		}
		out.Commits = append(out.Commits, bc)
	}
	return out, nil
}

// History implements release.Repo.
func (r releaseRepo) History(ctx context.Context, sha string, limit int) ([]string, error) {
	return r.app.History(ctx, r.token, r.owner, r.name, sha, limit)
}

// CleanMerge implements release.Repo.
func (r releaseRepo) CleanMerge(ctx context.Context, sha string, parents []string, ancestor string) (bool, error) {
	return r.app.CleanMerge(ctx, r.token, r.owner, r.name, sha, parents, ancestor)
}

// Files implements release.Repo.
func (r releaseRepo) Files(ctx context.Context, sha string) (files []string, all bool, err error) {
	return r.app.ListCommitFiles(ctx, r.token, r.owner, r.name, sha)
}

// ReadFile implements release.Repo.
func (r releaseRepo) ReadFile(ctx context.Context, sha, path string) (body []byte, found bool, err error) {
	body, found, err = r.app.ReadFile(ctx, r.token, r.owner, r.name, path, sha)
	if errors.Is(err, errNotPlain) {
		return nil, true, nil // a folder or a link in its place says nothing
	}
	return body, found, err
}

// Checks implements release.Repo.
func (r releaseRepo) Checks(ctx context.Context, sha string) ([]model.Check, error) {
	runs, total, err := r.app.ListCheckRuns(ctx, r.token, r.owner, r.name, sha)
	if err != nil {
		return nil, err
	}
	if total > len(runs) {
		return nil, fmt.Errorf("commit %s has %d check runs, more than are read", sha, total)
	}
	var out []model.Check
	for i := range runs {
		if slices.Contains(r.apps, runs[i].App.ID) {
			out = append(out, model.Check{Name: runs[i].Name, Status: runs[i].Status, Conclusion: runs[i].Conclusion, ID: runs[i].ID})
		}
	}
	return out, nil
}
