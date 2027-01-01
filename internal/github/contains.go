package github

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// Contains implements reaction.Commits. Both hashes are full ones.
func (f CommitFinder) Contains(ctx context.Context, tenantID, repo, head, sha string) (bool, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) || (head != "" && !gitsha.Full(head)) {
		return false, errx.Validation("bad repo or commit sha")
	}
	tok, _, err := f.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read"})
	if errors.Is(err, ErrAppNoAccess) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if head == "" {
		if head, err = f.App.DefaultBranchHead(ctx, tok, owner, name); err != nil {
			return false, err
		}
	}
	if head == sha {
		return true, nil
	}
	var out struct {
		Status string `json:"status"`
	}
	status, err := f.App.callUpTo(ctx, compareMaxBytes, http.MethodGet, "/repos/"+owner+"/"+name+"/compare/"+sha+"..."+head+"?per_page=1", "token "+tok, nil, &out)
	if status == http.StatusNotFound {
		return false, nil // the repo has no such commit any more
	}
	if err != nil {
		return false, err
	}
	switch out.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, errors.New("github compare: no known status")
}
