package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// PRCommitsAPI reads commits as the GitHub App, with a token that can only read.
type PRCommitsAPI struct{ App *AppClient }

var _ prcommits.GitHub = PRCommitsAPI{}

var _ interface {
	Between(ctx context.Context, tenantID, repo, base, head string) ([]prcommits.Commit, int, error)
} = PRCommitsAPI{}

// PRCommits lists the commits of a pull request.
func (p PRCommitsAPI) PRCommits(ctx context.Context, tenantID, repo string, number int) ([]prcommits.Commit, error) {
	return p.read(ctx, tenantID, repo, func(token, owner, name string) ([]PRCommit, error) {
		return p.App.ListPRCommits(ctx, token, owner, name, number)
	})
}

// Between lists the commits that head has and base has not, the oldest first, and how
// many there are. GitHub lists the newest 10,000, so of more than that the oldest are
// missing. -1: GitHub cannot compare them (a commit is gone, or they have nothing in
// common). Both are commits, not branches, so the answer cannot change between two pages
// or two reads.
func (p PRCommitsAPI) Between(ctx context.Context, tenantID, repo, base, head string) ([]prcommits.Commit, int, error) {
	total := 0
	list, err := p.read(ctx, tenantID, repo, func(token, owner, name string) ([]PRCommit, error) {
		got, n, known, err := p.App.NewestBetween(ctx, token, owner, name, base, head)
		if err != nil {
			return nil, err
		}
		if !known {
			total = -1
			return nil, nil
		}
		total = n
		out := make([]PRCommit, len(got))
		for i := range got {
			out[i].SHA, out[i].Commit.Message = got[i].SHA, got[i].Commit.Message
			for _, parent := range got[i].Parents {
				out[i].Parents = append(out[i].Parents, struct {
					SHA string `json:"sha"`
				}{parent.SHA})
			}
		}
		return out, nil
	})
	return list, total, err
}

// History lists a commit and what is before it.
func (p PRCommitsAPI) History(ctx context.Context, tenantID, repo, sha string) ([]prcommits.Commit, error) {
	return p.read(ctx, tenantID, repo, func(token, owner, name string) ([]PRCommit, error) {
		return p.App.listHistory(ctx, token, owner, name, sha)
	})
}

func (p PRCommitsAPI) read(ctx context.Context, tenantID, repo string, list func(token, owner, name string) ([]PRCommit, error)) ([]prcommits.Commit, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := p.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read", "pull_requests": "read"})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, fmt.Errorf("%w: %w", prcommits.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	got, err := list(tok, owner, name)
	if err != nil {
		return nil, err
	}
	out := make([]prcommits.Commit, 0, len(got))
	for i := range got {
		c := prcommits.Commit{SHA: got[i].SHA, Message: got[i].Commit.Message}
		for _, parent := range got[i].Parents {
			c.Parents = append(c.Parents, parent.SHA)
		}
		out = append(out, c)
	}
	return out, nil
}

// maxHistory is how many commits listHistory reads. One that is further back
// stays unproven.
const maxHistory = 1000

// listHistory returns sha and the commits before it, the newest first.
func (a *AppClient) listHistory(ctx context.Context, token, owner, name, sha string) ([]PRCommit, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, errx.Validation("bad repo or commit sha")
	}
	const page = 100
	var all []PRCommit
	for n := 1; len(all) < maxHistory; n++ {
		var got []PRCommit
		path := fmt.Sprintf("/repos/%s/%s/commits?sha=%s&per_page=%d&page=%d", owner, name, sha, page, n)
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
