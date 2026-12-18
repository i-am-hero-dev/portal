package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// ErrMergeRefused: GitHub answered the merge call with 405, 409 or 422: the
// PR is not mergeable now, or its head moved since we looked (HERO-171).
var ErrMergeRefused = errors.New("github refused the merge")

// PRInfo is a pull request as the auto-merge gate needs it.
type PRInfo struct {
	Number int    `json:"number"`
	State  string `json:"state"` // open or closed
	Merged bool   `json:"merged"`
	Draft  bool   `json:"draft"`
	// MergeableState is GitHub's verdict: clean, dirty, blocked, behind,
	// unstable, draft, has_hooks or unknown (still being computed).
	MergeableState string `json:"mergeable_state"`
	// ChangedFiles is how many files the PR changes (the gate lists them).
	ChangedFiles int `json:"changed_files"`
	Head         struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
		// Repo is the repo the head branch lives in: a fork differs from
		// the base repo (HERO-343).
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	// Base is the branch the PR merges into, and the repo's default branch.
	Base struct {
		Ref  string `json:"ref"`
		Repo struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
		} `json:"repo"`
	} `json:"base"`
}

// CheckRunInfo is one check run on a commit.
type CheckRunInfo struct {
	Name       string `json:"name"`
	Status     string `json:"status"`     // queued, in_progress, completed
	Conclusion string `json:"conclusion"` // success, failure, ... ("" until completed)
	// App is the GitHub App that made the run: any app with checks:write can
	// create a run of any name, so the id says whose word it is (HERO-343).
	App struct {
		ID int64 `json:"id"`
	} `json:"app"`
}

// MaxCheckRuns is how many check runs one page reads; a commit with more is
// refused by the gate rather than judged on a part of its checks.
const MaxCheckRuns = 100

// MergeToken returns an installation token for owner/name that can merge a
// PR (contents + pull requests: write) and read its check runs (checks:
// read). Like RepoToken it needs the installation to be bound to tenantID.
func (a *AppClient) MergeToken(ctx context.Context, tenantID, owner, name string) (string, time.Time, error) {
	return a.mintToken(ctx, tenantID, owner, name, map[string]string{"contents": "write", "pull_requests": "write", "checks": "read"})
}

// GetPR reads one pull request.
func (a *AppClient) GetPR(ctx context.Context, token, owner, name string, number int) (*PRInfo, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 {
		return nil, errx.Validation("bad repo or pull request number")
	}
	var pr PRInfo
	if _, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number), "token "+token, nil, &pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

// ListCheckRuns returns the latest check runs of a commit (at most
// MaxCheckRuns) and the total GitHub knows of.
func (a *AppClient) ListCheckRuns(ctx context.Context, token, owner, name, sha string) (runs []CheckRunInfo, total int, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, 0, errx.Validation("bad repo or commit sha")
	}
	var out struct {
		Total int            `json:"total_count"`
		Runs  []CheckRunInfo `json:"check_runs"`
	}
	path := "/repos/" + owner + "/" + name + "/commits/" + sha + "/check-runs?filter=latest&per_page=" + strconv.Itoa(MaxCheckRuns)
	if _, err = a.call(ctx, http.MethodGet, path, "token "+token, nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Runs, out.Total, nil
}

// SquashMerge squash-merges the PR as the App. sha is the head the caller
// judged: GitHub refuses (409) when the head moved since, so a push between
// the check and the merge is never merged unseen.
func (a *AppClient) SquashMerge(ctx context.Context, token, owner, name string, number int, sha, title string) error {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 || !gitsha.Full(sha) {
		return errx.Validation("bad repo, pull request number or commit sha")
	}
	req := map[string]string{"merge_method": "squash", "sha": sha, "commit_title": title}
	var out struct {
		Merged bool `json:"merged"`
	}
	status, err := a.call(ctx, http.MethodPut, "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number)+"/merge", "token "+token, req, &out)
	switch status {
	case http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", ErrMergeRefused, err)
	}
	if err != nil {
		return err
	}
	if !out.Merged {
		return fmt.Errorf("%w: GitHub did not report the PR as merged", ErrMergeRefused)
	}
	return nil
}

// PRFile is one changed file of a pull request.
type PRFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"` // set on a rename
}

// ListPRFiles returns the changed files of a PR (at most MaxPRFiles, one
// page). Both names of a rename are returned: moving a file out of .github/
// is as sensitive as editing it (HERO-263).
func (a *AppClient) ListPRFiles(ctx context.Context, token, owner, name string, number int) ([]string, error) {
	names, _, err := a.ListPRFilesRaw(ctx, token, owner, name, number)
	return names, err
}

// ListPRFilesRaw is ListPRFiles that also says how many entries GitHub
// returned. A rename is one entry with two names, so the count of names can
// reach the PR's changed_files while a file is missing; callers that must know
// the listing is complete compare the entries with changed_files.
func (a *AppClient) ListPRFilesRaw(ctx context.Context, token, owner, name string, number int) (names []string, records int, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 {
		return nil, 0, errx.Validation("bad repo or pull request number")
	}
	var files []PRFile
	path := "/repos/" + owner + "/" + name + "/pulls/" + strconv.Itoa(number) + "/files?per_page=" + strconv.Itoa(MaxPRFiles)
	if _, err = a.call(ctx, http.MethodGet, path, "token "+token, nil, &files); err != nil {
		return nil, 0, err
	}
	names = make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Filename)
		if f.PreviousFilename != "" {
			names = append(names, f.PreviousFilename)
		}
	}
	return names, len(files), nil
}

// MaxPRFiles is how many changed files one read lists; a PR with more is
// blocked by the auto-merge gate rather than judged on a part of its files.
const MaxPRFiles = 100
