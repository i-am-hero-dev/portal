package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/publish"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// PublishAPI is what iamhero does at GitHub to publish a library.
type PublishAPI struct{ App *AppClient }

var _ publish.GitHub = PublishAPI{}

// token is one for a single repo; repo is owner/name.
func (p PublishAPI) token(ctx context.Context, use publish.Where, repo string, perms map[string]string) (tok, path string, err error) {
	owner, name, _ := strings.Cut(repo, "/")
	tok, _, err = p.App.mintToken(ctx, &ghinstall.Use{TenantID: use.TenantID, ProjectID: use.ProjectID}, owner, name, perms)
	if err != nil {
		return "", "", fmt.Errorf("token for %s: %w", repo, err)
	}
	return tok, "/repos/" + owner + "/" + name, nil
}

// StartCheck implements publish.GitHub. The workflow runs as it is on the default
// branch, so a branch cannot bring a softer check.
func (p PublishAPI) StartCheck(ctx context.Context, use publish.Where, lib publish.Library, c *publish.Check) error {
	run, err := p.CheckRun(ctx, use, lib, c)
	if err != nil || run != nil {
		return err
	}
	tok, repo, err := p.token(ctx, use, lib.CheckRepo, map[string]string{permActions: permWrite})
	if err != nil {
		return err
	}
	branch, err := p.defaultBranch(ctx, tok, repo)
	if err != nil {
		return err
	}
	_, err = p.App.call(ctx, http.MethodPost, repo+"/actions/workflows/"+url.PathEscape(lib.Workflow)+"/dispatches", "token "+tok,
		map[string]any{"ref": branch, "inputs": map[string]string{"ask": c.Ask, "version": c.Version, "commit": c.SHA, "id": c.ID}}, nil)
	return err
}

// CheckRun implements publish.GitHub.
func (p PublishAPI) CheckRun(ctx context.Context, use publish.Where, lib publish.Library, c *publish.Check) (*publish.Run, error) {
	tok, repo, err := p.token(ctx, use, lib.CheckRepo, map[string]string{permActions: "read"})
	if err != nil {
		return nil, err
	}
	branch, err := p.defaultBranch(ctx, tok, repo)
	if err != nil {
		return nil, err
	}
	var page struct {
		Runs []struct {
			Title      string `json:"display_title"`
			Branch     string `json:"head_branch"`
			Event      string `json:"event"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			URL        string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	path := repo + "/actions/workflows/" + url.PathEscape(lib.Workflow) + "/runs?per_page=30&event=" + eventDispatch + "&branch=" + url.QueryEscape(branch)
	if _, err = p.App.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+tok, nil, &page); err != nil {
		return nil, err
	}
	for i := range page.Runs { // newest first
		r := &page.Runs[i]
		if r.Title == c.Title() && r.Branch == branch && r.Event == eventDispatch {
			return &publish.Run{Done: r.Status == "completed", OK: r.Conclusion == "success", URL: r.URL}, nil
		}
	}
	return nil, nil
}

func (p PublishAPI) defaultBranch(ctx context.Context, tok, repo string) (string, error) {
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err := p.App.call(ctx, http.MethodGet, repo, "token "+tok, nil, &r); err != nil {
		return "", err
	}
	if r.DefaultBranch == "" {
		return "", fmt.Errorf("github: %s has no default branch", repo)
	}
	return r.DefaultBranch, nil
}

// TagVersion implements publish.GitHub. For "workflows" see TagRelease.
func (p PublishAPI) TagVersion(ctx context.Context, use publish.Where, v *taskmodel.Publish) error {
	owner, name, err := commitOf(v.Repo, v.SHA)
	if err != nil {
		return err
	}
	tok, repo, err := p.token(ctx, use, v.Repo, map[string]string{permContents: permWrite, "workflows": permWrite})
	if err != nil {
		return err
	}
	there, err := ReleaseAPI{App: p.App}.putTag(ctx, tok, owner, name, v.Version, v.SHA)
	if err == nil || !there {
		return err
	}
	// Ours from an attempt whose answer was lost, or somebody else's.
	var c struct {
		SHA string `json:"sha"`
	}
	if _, err = p.App.call(ctx, http.MethodGet, repo+"/commits/"+url.PathEscape("refs/tags/"+v.Version), "token "+tok, nil, &c); err != nil {
		return err
	}
	if c.SHA != v.SHA {
		return errx.Conflict(v.Version + " is there already, on another commit")
	}
	return nil
}

// Published implements publish.GitHub.
func (p PublishAPI) Published(ctx context.Context, use publish.Where, v *taskmodel.Publish) (bool, error) {
	tok, repo, err := p.token(ctx, use, v.Repo, map[string]string{permContents: "read"})
	if err != nil {
		return false, err
	}
	var r struct {
		Draft bool `json:"draft"`
	}
	code, err := p.App.call(ctx, http.MethodGet, repo+"/releases/tags/"+url.PathEscape(v.Version), "token "+tok, nil, &r)
	if code == http.StatusNotFound {
		return false, nil
	}
	return err == nil && !r.Draft, err
}
