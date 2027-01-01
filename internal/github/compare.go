package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

const (
	comparePage = 100
	// compareMaxBytes bounds one page: the first one also carries the diffs of
	// up to 300 files, which cannot be left out.
	compareMaxBytes = 32 << 20
)

// ComparedCommit is one commit between two others.
type ComparedCommit struct {
	SHA    string `json:"sha"`
	URL    string `json:"html_url"`
	Commit struct {
		Message   string `json:"message"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// BranchReadToken returns a token that reads the commits and check runs of
// owner/name and can change nothing.
func (a *AppClient) BranchReadToken(ctx context.Context, use *ghinstall.Use, owner, name string) (string, time.Time, error) {
	return a.mintToken(ctx, use, owner, name, map[string]string{"contents": "read", "checks": "read"})
}

// CommitsBetween lists the commits that head has and base has not. total is how
// many there are; with more than limit none are returned. known is false when
// the repo has no commit base.
func (a *AppClient) CommitsBetween(ctx context.Context, token, owner, name, base, head string, limit int) (commits []ComparedCommit, total int, known bool, err error) {
	return a.compared(ctx, token, owner, name, base, head, func(total int) bool { return total <= limit })
}

// NewestBetween is CommitsBetween without a limit. GitHub lists no more than the newest
// 10,000, so with a larger total the older ones are missing.
func (a *AppClient) NewestBetween(ctx context.Context, token, owner, name, base, head string) (commits []ComparedCommit, total int, known bool, err error) {
	return a.compared(ctx, token, owner, name, base, head, func(int) bool { return true })
}

func (a *AppClient) compared(ctx context.Context, token, owner, name, base, head string, wanted func(total int) bool) (commits []ComparedCommit, total int, known bool, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(base) || !gitsha.Full(head) {
		return nil, 0, false, errx.Validation("bad repo or commit sha")
	}
	for page := 1; ; page++ {
		var out struct {
			Listed  int              `json:"total_commits"` // at most 10,000, however many there are
			Ahead   int              `json:"ahead_by"`
			Commits []ComparedCommit `json:"commits"`
		}
		path := "/repos/" + owner + "/" + name + "/compare/" + base + "..." + head + "?per_page=" + strconv.Itoa(comparePage) + "&page=" + strconv.Itoa(page)
		status, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+token, nil, &out)
		if status == http.StatusNotFound {
			return nil, 0, false, nil
		}
		if err != nil {
			return nil, 0, false, err
		}
		total = max(out.Listed, out.Ahead)
		if !wanted(total) {
			return nil, total, true, nil
		}
		commits = append(commits, out.Commits...)
		if len(commits) >= out.Listed {
			return commits, total, true, nil
		}
		if len(out.Commits) == 0 {
			return nil, 0, false, fmt.Errorf("github compare: %w: %d of %d", errShortList, len(commits), out.Listed)
		}
	}
}

var errShortList = errors.New("the list of commits ended early")

// History lists sha and the newest commits it is built on, up to limit.
func (a *AppClient) History(ctx context.Context, token, owner, name, sha string, limit int) ([]string, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, errx.Validation("bad repo or commit sha")
	}
	var shas []string
	for page := 1; len(shas) < limit; page++ {
		var out []ComparedCommit
		path := "/repos/" + owner + "/" + name + "/commits?sha=" + sha + "&per_page=" + strconv.Itoa(comparePage) + "&page=" + strconv.Itoa(page)
		if _, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+token, nil, &out); err != nil {
			return nil, err
		}
		for i := range out {
			shas = append(shas, out[i].SHA)
		}
		if len(out) < comparePage {
			break
		}
	}
	return shas[:min(len(shas), limit)], nil
}
