package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// RepoFiles reads the files that tasks link to, as the GitHub App with a token
// that can only read that one repo.
type RepoFiles struct{ App *AppClient }

var _ repofile.GitHub = RepoFiles{}

const (
	// contentsAnswer fits a file of 1 MB in base64: GitHub leaves the content
	// of a bigger one out of this answer.
	contentsAnswer = 2 << 20
	// blobAnswer fits a file of repofile.MaxSize in base64 with line breaks.
	blobAnswer = 8 << 20
)

// ReadAt reads path of repo at a commit; sha may be shortened.
func (r RepoFiles) ReadAt(ctx context.Context, use *ghinstall.Use, repo, sha, path string) (*repofile.Read, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return nil, repofile.Refuse("the repo name is not valid")
	}
	token, _, err := r.App.ReadToken(ctx, use, owner, name)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, repofile.Refuse(err.Error())
	}
	if err != nil {
		return nil, err
	}
	auth := "token " + token
	if !gitsha.Full(sha) {
		if sha, err = r.wholeSHA(ctx, auth, repo, sha); err != nil {
			return nil, err
		}
	}
	return r.contents(ctx, auth, repo, sha, path)
}

// wholeSHA finds the commit that a shortened id names. GitHub also takes a
// branch here, so the answer must begin with what was asked for: a branch that
// is named like a commit id is refused.
func (r RepoFiles) wholeSHA(ctx context.Context, auth, repo, short string) (string, error) {
	var commit struct {
		SHA string `json:"sha"`
	}
	status, err := r.App.callUpTo(ctx, blobAnswer, http.MethodGet, "/repos/"+repo+"/commits/"+url.PathEscape(short)+"?per_page=1", auth, nil, &commit)
	if status == http.StatusNotFound || status == http.StatusUnprocessableEntity {
		return "", repofile.Refuse("the repo has no single commit " + short)
	}
	if forbidden(status, err) {
		return "", errMayNot
	}
	if err != nil {
		return "", err
	}
	if !gitsha.Full(commit.SHA) || !strings.HasPrefix(commit.SHA, short) {
		return "", repofile.Refuse(short + " is not a commit SHA of the repo")
	}
	return commit.SHA, nil
}

var errMayNot = repofile.Refuse("the GitHub App may not read the files of this repo")

// forbidden tells a missing permission from the rate limit, which is a 403 too.
func forbidden(status int, err error) bool {
	var limited *RateLimitError
	return status == http.StatusForbidden && !errors.As(err, &limited)
}

func (r RepoFiles) contents(ctx context.Context, auth, repo, sha, path string) (*repofile.Read, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	var raw json.RawMessage
	status, err := r.App.callUpTo(ctx, contentsAnswer, http.MethodGet, "/repos/"+repo+"/contents/"+strings.Join(parts, "/")+"?ref="+sha, auth, nil, &raw)
	if status == http.StatusNotFound {
		return nil, repofile.Refuse("the repo has no such file at this commit")
	}
	if forbidden(status, err) {
		if strings.Contains(err.Error(), "too_large") { // GitHub's answer for a file over 100 MB
			return nil, repofile.Refuse(repofile.TooBig)
		}
		return nil, errMayNot
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		SHA      string `json:"sha"`
		Size     int    `json:"size"`
	}
	if bytes.HasPrefix(raw, []byte("[")) { // a folder is a list
		return nil, repofile.Refuse("this path is a folder, not a file")
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("github: decode a file of %s: %w", repo, err)
	}
	if f.Type != "file" || !gitsha.Full(f.SHA) {
		return nil, repofile.Refuse("this path is not a plain file")
	}
	if f.Size > repofile.MaxSize {
		return nil, repofile.Refuse(repofile.TooBig)
	}
	if f.Encoding != "base64" {
		if _, err = r.App.callUpTo(ctx, blobAnswer, http.MethodGet, "/repos/"+repo+"/git/blobs/"+f.SHA, auth, nil, &f); err != nil {
			return nil, err
		}
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil || len(data) != f.Size {
		return nil, fmt.Errorf("github: a file of %s came incomplete (%d of %d bytes)", repo, len(data), f.Size)
	}
	return &repofile.Read{SHA: sha, Blob: f.SHA, Data: data}, nil
}
