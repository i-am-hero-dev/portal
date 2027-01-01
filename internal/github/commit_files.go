package github

import (
	"context"
	"net/http"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// MaxCommitFiles is how many files GitHub lists for one commit; a commit with
// that many may have more, so the list is not taken as the whole change.
const MaxCommitFiles = 300

// ListCommitFiles returns the changed files of one commit, both names of a
// rename, and whether the list is the whole change. It is used for work that
// has no pull request (a manual commit), to classify it for the task tier.
func (a *AppClient) ListCommitFiles(ctx context.Context, token, owner, name, sha string) (files []string, full bool, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return nil, false, errx.Validation("bad repo or commit sha")
	}
	var out struct {
		Files []PRFile `json:"files"`
	}
	if _, err := a.callUpTo(ctx, compareMaxBytes, http.MethodGet, "/repos/"+owner+"/"+name+"/commits/"+sha, "token "+token, nil, &out); err != nil {
		return nil, false, err
	}
	for _, f := range out.Files {
		files = append(files, f.Filename)
		if f.PreviousFilename != "" {
			files = append(files, f.PreviousFilename)
		}
	}
	return files, len(out.Files) < MaxCommitFiles, nil
}
