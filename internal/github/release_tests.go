package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/release"
)

var _ release.Tester = ReleaseAPI{}

const (
	permActions   = "actions"
	eventDispatch = "workflow_dispatch"
)

// TestRuns implements release.Tester.
func (r ReleaseAPI) TestRuns(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, workflow, sha string) ([]release.TestRun, error) {
	owner, name, err := commitOf(repo, sha)
	if err != nil {
		return nil, err
	}
	tok, _, err := r.App.mintToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name, map[string]string{permActions: "read"})
	if err != nil {
		return nil, fmt.Errorf("token to read the runs of a workflow: %w", err)
	}
	var out []release.TestRun
	for _, query := range []string{"head_sha=" + sha, "event=" + eventDispatch} {
		var page struct {
			Runs []struct {
				SHA        string    `json:"head_sha"`
				Ref        string    `json:"head_branch"`
				Event      string    `json:"event"`
				Status     string    `json:"status"`
				Conclusion string    `json:"conclusion"`
				UpdatedAt  time.Time `json:"updated_at"`
			} `json:"workflow_runs"`
		}
		path := workflowPath(owner, name, workflow) + "/runs?exclude_pull_requests=true&per_page=30&" + query
		if _, err = r.App.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+tok, nil, &page); err != nil {
			return nil, err
		}
		for i := range page.Runs {
			w := &page.Runs[i]
			out = append(out, release.TestRun{SHA: w.SHA, Ref: w.Ref, Dispatched: w.Event == eventDispatch, Nightly: w.Event == "schedule", Status: w.Status, Conclusion: w.Conclusion, EndedAt: w.UpdatedAt})
		}
	}
	return out, nil
}

// StartTests implements release.Tester. For "workflows" see TagRelease.
func (r ReleaseAPI) StartTests(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, workflow, sha string) error {
	owner, name, err := commitOf(repo, sha)
	if err != nil {
		return err
	}
	tok, _, err := r.App.mintToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name,
		map[string]string{permContents: permWrite, "workflows": permWrite, permActions: permWrite})
	if err != nil {
		return fmt.Errorf("token to start tests: %w", err)
	}
	if there, perr := r.putTag(ctx, tok, owner, name, release.TestsTag(sha), sha); perr != nil && !there {
		return perr
	}
	code, err := r.App.call(ctx, http.MethodPost, workflowPath(owner, name, workflow)+"/dispatches", "token "+tok, map[string]string{"ref": release.TestsTag(sha)}, nil)
	if err != nil && (code < http.StatusMultipleChoices || code >= http.StatusInternalServerError) {
		return fmt.Errorf("%w: %w", release.ErrTestsUnsure, err) // code 0: no answer at all
	}
	return err
}

// RemoveTestsTag implements release.Tester.
func (r ReleaseAPI) RemoveTestsTag(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, sha string) error {
	owner, name, err := commitOf(repo, sha)
	if err != nil {
		return err
	}
	tok, _, err := r.App.mintToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name, map[string]string{permContents: permWrite, "workflows": permWrite})
	if err != nil {
		return fmt.Errorf("token to remove a tag: %w", err)
	}
	return r.removeTag(ctx, tok, owner, name, release.TestsTag(sha))
}

func workflowPath(owner, name, workflow string) string {
	return "/repos/" + owner + "/" + name + "/actions/workflows/" + url.PathEscape(workflow)
}
