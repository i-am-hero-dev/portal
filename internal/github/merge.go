package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// ErrMergeRefused: GitHub answered the merge call with 405, 409 or 422: the
// PR is not mergeable now, or its head moved since we looked (HERO-171).
var ErrMergeRefused = errors.New("github refused the merge")

// errNoPR: the repo has no pull request with this number.
var errNoPR = errors.New("github: no such pull request")

// PRInfo is a pull request as the auto-merge gate needs it.
type PRInfo struct {
	Number int    `json:"number"`
	State  string `json:"state"` // open or closed
	Merged bool   `json:"merged"`
	Draft  bool   `json:"draft"`
	// MergeCommitSHA is the commit the merge made; of an open PR only a trial.
	MergeCommitSHA string `json:"merge_commit_sha"`
	Commits        int    `json:"commits"`
	// MergeableState is GitHub's verdict: clean, dirty, blocked, behind,
	// unstable, draft, has_hooks or unknown (still being computed).
	MergeableState string `json:"mergeable_state"`
	// ChangedFiles is how many files the PR changes (the gate lists them).
	ChangedFiles int `json:"changed_files"`
	Labels       []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Head struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
		// Repo is the repo the head branch lives in: a fork differs from
		// the base repo (HERO-343).
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	// Base is the branch the PR merges into with the commit GitHub compares the PR
	// with, and the repo's default branch.
	Base struct {
		SHA  string `json:"sha"`
		Ref  string `json:"ref"`
		Repo struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
		} `json:"repo"`
	} `json:"base"`
}

// CheckRunInfo is one check run on a commit.
type CheckRunInfo struct {
	// ID is also the id of the job, for a run of GitHub Actions.
	ID         int64  `json:"id"`
	URL        string `json:"html_url"`
	Name       string `json:"name"`
	Status     string `json:"status"`     // queued, in_progress, completed
	Conclusion string `json:"conclusion"` // success, failure, ... ("" until completed)
	Suite      struct {
		ID int64 `json:"id"`
	} `json:"check_suite"`
	// StartedAt and CompletedAt are zero when GitHub sends null.
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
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
// read). Like RepoToken the installation must be usable for use.
func (a *AppClient) MergeToken(ctx context.Context, use *ghinstall.Use, owner, name string) (string, time.Time, error) {
	return a.mintToken(ctx, use, owner, name, map[string]string{"contents": permWrite, "pull_requests": permWrite, "checks": "read"})
}

// GetPR reads one pull request.
func (a *AppClient) GetPR(ctx context.Context, token, owner, name string, number int) (*PRInfo, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 {
		return nil, errx.Validation("bad repo or pull request number")
	}
	var pr PRInfo
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number), "token "+token, nil, &pr)
	if status == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %w", errNoPR, err)
	}
	if err != nil {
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

// PRCommit is one commit of a pull request.
type PRCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
	} `json:"commit"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// prCommitsMaxBytes bounds one page: a hundred long messages, signed ones twice.
const prCommitsMaxBytes = 16 << 20

// ListPRCommits returns the commits of a PR, the oldest first. GitHub lists at
// most 250 of them.
func (a *AppClient) ListPRCommits(ctx context.Context, token, owner, name string, number int) ([]PRCommit, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 {
		return nil, errx.Validation("bad repo or pull request number")
	}
	const page = 100
	var all []PRCommit
	for n := 1; len(all) < automerge.MaxPRCommits; n++ {
		var got []PRCommit
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/commits?per_page=%d&page=%d", owner, name, number, page, n)
		if _, err := a.callUpTo(ctx, prCommitsMaxBytes, http.MethodGet, path, "token "+token, nil, &got); err != nil {
			return nil, err
		}
		all = append(all, got...)
		if len(got) < page {
			break
		}
	}
	return all, nil
}

// SquashMerge squash-merges the PR as the App and returns the sha of the commit
// it made. sha is the head the caller
// judged: GitHub refuses (409) when the head moved since, so a push between
// the check and the merge is never merged unseen.
func (a *AppClient) SquashMerge(ctx context.Context, token, owner, name string, number int, sha string, msg automerge.Message) (string, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 || !gitsha.Full(sha) {
		return "", errx.Validation("bad repo, pull request number or commit sha")
	}
	req := map[string]string{"merge_method": "squash", "sha": sha, "commit_title": msg.Title, "commit_message": msg.Body}
	var out struct {
		SHA    string `json:"sha"`
		Merged bool   `json:"merged"`
	}
	status, err := a.call(ctx, http.MethodPut, "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number)+"/merge", "token "+token, req, &out)
	switch status {
	case http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity:
		return "", fmt.Errorf("%w: %w", ErrMergeRefused, err)
	}
	if err != nil {
		return "", err
	}
	if !out.Merged {
		return "", fmt.Errorf("%w: GitHub did not report the PR as merged", ErrMergeRefused)
	}
	return out.SHA, nil
}
