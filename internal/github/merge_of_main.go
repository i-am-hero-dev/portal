package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/guardpaths"
	"iamhero.dev/pkg/reponame"
)

// MergeOfMainAPI reads whether a commit is a merge of the default branch.
type MergeOfMainAPI struct{ App *AppClient }

var _ automerge.Merges = MergeOfMainAPI{}

// MergedFrom implements automerge.Merges. A repo that iamhero may not read gives "", as does
// a commit that the default branch has: which parent is whose is not known then.
func (m MergeOfMainAPI) MergedFrom(ctx context.Context, tenantID, repo, sha string) (first string, agentText bool, err error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return "", false, errx.Validation("bad repo or commit sha")
	}
	tok, _, err := m.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read"})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	path := "/repos/" + owner + "/" + name
	var commit struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	if _, err = m.App.callUpTo(ctx, compareMaxBytes, http.MethodGet, path+"/git/commits/"+sha, "token "+tok, nil, &commit); err != nil {
		return "", false, fmt.Errorf("read the parents: %w", err)
	}
	if len(commit.Parents) != 2 {
		return "", false, nil
	}
	_, main, err := m.App.DefaultBranch(ctx, tok, owner, name)
	if err != nil {
		return "", false, fmt.Errorf("read the default branch: %w", err)
	}
	second := commit.Parents[1].SHA
	_, onMain, err := m.App.sinceBase(ctx, tok, path, second, main)
	if err != nil || onMain != second { // an unknown answer counts as not on it
		return "", false, err
	}
	first = commit.Parents[0].SHA
	// Whether the default branch has the merge already.
	if _, left, err := m.App.sinceBase(ctx, tok, path, main, sha); err != nil || left == sha {
		return "", false, err
	}
	// What the ok of first was about: a merge can drop an agent text from the change or add one.
	files, _, err := m.App.sinceBase(ctx, tok, path, second, first)
	if err != nil {
		return "", false, err
	}
	return first, holdsAgentText(files), nil
}

// holdsAgentText reports whether the change holds an agent text, under either name of a
// rename, or has more files than are listed.
func holdsAgentText(files []ComparedFile) bool {
	return len(files) >= MaxCommitFiles || slices.ContainsFunc(files, func(f ComparedFile) bool {
		return guardpaths.AgentText(f.Filename) || guardpaths.AgentText(f.Previous)
	})
}
