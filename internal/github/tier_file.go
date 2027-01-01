package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// TierFilePath is where a repo keeps its tier set.
const TierFilePath = ".iamhero/tier.yaml"

// TierFiles reads .iamhero/tier.yaml for the task tier sets, as the iamhero
// GitHub App with a read-only token. It reuses AppClient's token minting and
// tenant binding, so a tenant can only read repos of its own installation.
type TierFiles struct{ App *AppClient }

var _ tasktier.Files = TierFiles{}

// ReadTierFile reads the file at the head of repo's DEFAULT branch. It never
// takes a branch from the caller: a feature branch that edits tier.yaml must
// not change the rules its own PR is judged by. When knownSHA is still the
// head, the file is not fetched again.
func (t TierFiles) ReadTierFile(ctx context.Context, tenantID, repo, knownSHA string) (tasktier.FileRead, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return tasktier.FileRead{}, errx.Validation("bad repo " + repo)
	}
	token, _, err := t.App.ReadToken(ctx, ghinstall.PolicyRead(tenantID), owner, name)
	if err != nil {
		return tasktier.FileRead{}, err
	}
	sha, err := t.App.DefaultBranchHead(ctx, token, owner, name)
	if err != nil {
		return tasktier.FileRead{}, err
	}
	if sha == knownSHA {
		return tasktier.FileRead{HeadSHA: sha, Unchanged: true}, nil
	}
	body, found, err := t.App.ReadFile(ctx, token, owner, name, TierFilePath, sha)
	if err != nil {
		return tasktier.FileRead{}, err
	}
	return tasktier.FileRead{HeadSHA: sha, Found: found, Content: body}, nil
}

var (
	// errEmptyRepo: the repo has no commit yet; GitHub answers 409 then.
	errEmptyRepo = errors.New("github: the repo is empty")
	// errNotPlain: a folder, a link or a file too large to read is at the path.
	errNotPlain = errors.New("is not a plain file")
)

// DefaultBranchHead returns the commit sha at the head of the repo's default
// branch.
func (a *AppClient) DefaultBranchHead(ctx context.Context, token, owner, name string) (string, error) {
	_, sha, err := a.DefaultBranch(ctx, token, owner, name)
	return sha, err
}

// DefaultBranch returns the name of the repo's default branch and the commit
// sha at its head.
func (a *AppClient) DefaultBranch(ctx context.Context, token, owner, name string) (branch, sha string, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return "", "", errx.Validation("bad repo name")
	}
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err = a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name, "token "+token, nil, &repo); err != nil {
		return "", "", err
	}
	if repo.DefaultBranch == "" {
		return "", "", errors.New("github: the repo has no default branch")
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	// The ref path keeps its slashes ("release/1"); each part is escaped.
	parts := strings.Split(repo.DefaultBranch, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/git/ref/heads/"+strings.Join(parts, "/"), "token "+token, nil, &ref)
	if status == http.StatusConflict {
		return "", "", fmt.Errorf("%w: %w", errEmptyRepo, err)
	}
	if err != nil {
		return "", "", err
	}
	if !gitsha.Full(ref.Object.SHA) {
		return "", "", fmt.Errorf("github: unexpected head sha %q", ref.Object.SHA)
	}
	return repo.DefaultBranch, ref.Object.SHA, nil
}

// ReadFile reads one file of a repo at a commit. found is false when the path
// does not exist there; a directory or an unreadable file is an error.
func (a *AppClient) ReadFile(ctx context.Context, token, owner, name, path, sha string) (content []byte, found bool, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, false, errx.Validation("bad repo or commit sha")
	}
	var f struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/contents/"+path+"?ref="+sha, "token "+token, nil, &f)
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return nil, false, fmt.Errorf("github: %s %w", path, errNotPlain)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return nil, false, fmt.Errorf("github: decode %s: %w", path, err)
	}
	return raw, true, nil
}
