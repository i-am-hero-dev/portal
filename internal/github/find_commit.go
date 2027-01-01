package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// permContents is the App permission for files and commits, permWrite the level that changes them.
const (
	permContents = "contents"
	permWrite    = "write"
)

var anySHA = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// CommitFinder finds a commit by its full or short hash as the GitHub App.
type CommitFinder struct{ App *AppClient }

var _ reaction.Commits = CommitFinder{}

// Find returns the commit of repo; reaction.ErrNoCommit when it is not there or
// the App cannot see the repo.
func (f CommitFinder) Find(ctx context.Context, tenantID, repo, sha string) (reaction.Commit, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !anySHA.MatchString(sha) {
		return reaction.Commit{}, errx.Validation("bad repo or commit sha")
	}
	tok, _, err := f.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read"})
	if errors.Is(err, ErrAppNoAccess) {
		return reaction.Commit{}, fmt.Errorf("%w: the GitHub App has no access to %s", reaction.ErrNoCommit, repo)
	}
	if err != nil {
		return reaction.Commit{}, err
	}
	at := "/repos/" + owner + "/" + name + "/commits/"
	c, err := f.read(ctx, tok, at, sha)
	if err != nil {
		return reaction.Commit{}, fmt.Errorf("read %s in %s: %w", sha, repo, err)
	}
	found := reaction.Commit{SHA: c.SHA, At: c.Commit.Committer.Date}
	for through := 0; ; through++ {
		if !c.noWork() {
			found.WorkAt = c.Commit.Committer.Date
			return found, nil
		}
		if through == maxNoWork || len(c.Parents) == 0 {
			found.WorkUnknown = true
			return found, nil
		}
		if c, err = f.read(ctx, tok, at, c.Parents[0].SHA); err != nil {
			return reaction.Commit{}, fmt.Errorf("read what %s was made on in %s: %w", sha, repo, err)
		}
	}
}

// maxNoWork is how many merges and commits of GitHub in a row are looked through.
const maxNoWork = 10

// webFlow is the committer of what is made with a button on GitHub.
const webFlow = "web-flow"

type foundCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Committer struct {
		Login string `json:"login"`
	} `json:"committer"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// noWork: it brings main into the branch, or GitHub made it.
func (c *foundCommit) noWork() bool {
	return len(c.Parents) > 1 || c.Committer.Login == webFlow
}

// read gets one commit from at, the commits address of a repo. ErrNoCommit is also the
// answer to a short sha that more than one commit begins with, or may begin with.
func (f CommitFinder) read(ctx context.Context, tok, at, sha string) (*foundCommit, error) {
	var out foundCommit
	// One file a page keeps the answer small: only the commit itself is read.
	status, err := f.App.callUpTo(ctx, 8<<20, http.MethodGet, at+sha+"?per_page=1", "token "+tok, nil, &out)
	if status == http.StatusNotFound || status == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("%w: it is not there", reaction.ErrNoCommit)
	}
	if err != nil {
		return nil, err
	}
	if !gitsha.Full(out.SHA) || !strings.HasPrefix(out.SHA, sha) {
		return nil, errors.New("github named another commit")
	}
	if gitsha.Full(sha) {
		return &out, nil
	}
	named, err := f.isRefName(ctx, tok, strings.TrimSuffix(at, "commits/"), sha)
	if err != nil {
		return nil, err
	}
	if named {
		return nil, fmt.Errorf("%w: a branch or tag is named %s, so it does not say which commit is meant", reaction.ErrNoCommit, sha)
	}
	return &out, nil
}

// isRefName tells whether a ref of the repo at that address has the name short. GitHub,
// like git, then answers with the commit of the ref, also when several commits begin
// with short: its answer does not show that the commit is the only one. A ref that is
// gone by now is not seen, so no review starts from a short sha.
func (f CommitFinder) isRefName(ctx context.Context, tok, repo, short string) (bool, error) {
	for _, in := range []string{"heads/", "tags/", ""} {
		status, err := f.App.call(ctx, http.MethodGet, repo+"git/ref/"+in+short, "token "+tok, nil, nil)
		if status == http.StatusNotFound {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("look for a ref named %s: %w", short, err)
		}
		return true, nil
	}
	return false, nil
}
