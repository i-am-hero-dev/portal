package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// JobLog implements automerge.Repo.
func (r mergeRepo) JobLog(ctx context.Context, job int64) (io.ReadCloser, error) {
	body, err := ReleaseAPI{App: r.app}.JobLog(ctx, r.use.TenantID, r.use.ProjectID, r.owner+"/"+r.name, job)
	switch {
	case errors.Is(err, release.ErrNoLog):
		return nil, fmt.Errorf("%w: %w", automerge.ErrNoLog, err)
	case errors.Is(err, errLogMissing):
		return nil, fmt.Errorf("%w: %w", automerge.ErrLogMissing, err)
	}
	return body, err
}

// RerunJob implements automerge.Repo.
func (r mergeRepo) RerunJob(ctx context.Context, job int64) error {
	tok, _, err := r.app.mintToken(ctx, &r.use, r.owner, r.name, map[string]string{permActions: permWrite})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return fmt.Errorf("%w, it needs the permission Actions: write: %w", automerge.ErrRerunRefused, err)
	}
	if err != nil {
		return fmt.Errorf("%w: token: %w", automerge.ErrRerunNotAsked, err)
	}
	job, again, err := r.jobToRun(ctx, tok, job)
	if err != nil {
		return fmt.Errorf("%w: %w", automerge.ErrRerunNotAsked, err)
	}
	if again {
		return nil
	}
	status, err := r.app.call(ctx, http.MethodPost, r.actions("jobs", job)+"/rerun", "token "+tok, nil, nil)
	var limited *RateLimitError
	if errors.As(err, &limited) {
		return fmt.Errorf("%w: %w", automerge.ErrRerunNotAsked, err)
	}
	if err == nil {
		return nil
	}
	switch status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", automerge.ErrRerunRefused, err)
	}
	return err
}

// WorkflowRuns implements automerge.Repo.
func (r mergeRepo) WorkflowRuns(ctx context.Context, sha string) ([]automerge.WorkflowRun, error) {
	if !gitsha.Full(sha) {
		return nil, errx.Validation("bad commit")
	}
	tok, _, err := r.app.mintToken(ctx, &r.use, r.owner, r.name, map[string]string{permActions: "read"})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, fmt.Errorf("%w: %w", automerge.ErrNoLog, err)
	}
	if err != nil {
		return nil, fmt.Errorf("token to read the runs of a commit: %w", err)
	}
	var got struct {
		Total int                     `json:"total_count"`
		Runs  []automerge.WorkflowRun `json:"workflow_runs"`
	}
	path := "/repos/" + r.owner + "/" + r.name + "/actions/runs?per_page=100&head_sha=" + sha
	if _, err = r.app.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+tok, nil, &got); err != nil {
		return nil, err
	}
	if got.Total > len(got.Runs) {
		return nil, fmt.Errorf("the commit has %d runs, more than the %d read", got.Total, len(got.Runs))
	}
	for i := range got.Runs { // the documentation of GitHub shows the path with a ref
		got.Runs[i].Path, _, _ = strings.Cut(got.Runs[i].Path, "@")
	}
	return got.Runs, nil
}

// WorkflowFile implements automerge.Repo.
func (r mergeRepo) WorkflowFile(ctx context.Context, path, sha string) ([]byte, error) {
	name, ok := strings.CutPrefix(path, prpolicy.WorkflowDir)
	if !ok || name == "" || name == ".." || strings.ContainsAny(name, "/\\") {
		return nil, nil // GitHub made that workflow itself
	}
	body, found, err := r.app.ReadFile(ctx, r.token, r.owner, r.name, prpolicy.WorkflowDir+url.PathEscape(name), sha)
	if errors.Is(err, errNotPlain) || err == nil && !found {
		return nil, nil
	}
	return body, err
}

// Workflows implements automerge.Repo. All are read at one commit.
func (r mergeRepo) Workflows(ctx context.Context) (map[string][]byte, error) {
	sha, err := r.app.DefaultBranchHead(ctx, r.token, r.owner, r.name)
	if errors.Is(err, errEmptyRepo) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the default branch: %w", err)
	}
	var dir []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	}
	list := "/repos/" + r.owner + "/" + r.name + "/contents/" + strings.TrimSuffix(prpolicy.WorkflowDir, "/") + "?ref=" + sha
	status, err := r.app.callUpTo(ctx, compareMaxBytes, http.MethodGet, list, "token "+r.token, nil, &dir)
	if status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the workflows: %w", err)
	}
	out := map[string][]byte{}
	for _, f := range dir {
		if f.Type == "dir" || !strings.HasSuffix(f.Path, ".yml") && !strings.HasSuffix(f.Path, ".yaml") {
			continue
		}
		if out[f.Path], err = r.WorkflowFile(ctx, f.Path, sha); err != nil {
			return nil, fmt.Errorf("read %s: %w", f.Path, err)
		}
		if out[f.Path] == nil { // it can be the one of the label
			return nil, fmt.Errorf("%s is listed and has no content that can be read", f.Path)
		}
	}
	return out, nil
}

func (r mergeRepo) actions(what string, id int64) string {
	return "/repos/" + r.owner + "/" + r.name + "/actions/" + what + "/" + strconv.FormatInt(id, 10)
}

type actionsJob struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Run     int64     `json:"run_id"`
	Attempt int       `json:"run_attempt"`
	Started time.Time `json:"started_at"`
}

// jobToRun says under which id the job can run again now, or that it was run again
// already: by a call whose answer was lost, or by a person. When only another job of the
// workflow was run again, GitHub lists this one anew, with another id and the same start.
func (r mergeRepo) jobToRun(ctx context.Context, tok string, id int64) (job int64, again bool, err error) {
	var j actionsJob
	if _, err = r.app.call(ctx, http.MethodGet, r.actions("jobs", id), "token "+tok, nil, &j); err != nil {
		return 0, false, err
	}
	var run struct {
		Status  string `json:"status"`
		Attempt int    `json:"run_attempt"`
	}
	if _, err = r.app.call(ctx, http.MethodGet, r.actions("runs", j.Run), "token "+tok, nil, &run); err != nil {
		return 0, false, err
	}
	if run.Attempt > j.Attempt {
		var now struct {
			Jobs []actionsJob `json:"jobs"`
		}
		if _, err = r.app.callUpTo(ctx, compareMaxBytes, http.MethodGet, r.actions("runs", j.Run)+"/jobs?filter=latest&per_page=100", "token "+tok, nil, &now); err != nil {
			return 0, false, err
		}
		i := slices.IndexFunc(now.Jobs, func(n actionsJob) bool { return n.Name == j.Name }) //nolint:gocritic // at most a hundred
		if i < 0 {
			return 0, false, errors.New("the newest attempt of the run does not list the job")
		}
		if !now.Jobs[i].Started.Equal(j.Started) {
			return 0, true, nil
		}
		id = now.Jobs[i].ID
	}
	if run.Status != "completed" {
		return 0, false, errors.New("its run is not over")
	}
	return id, false, nil
}
