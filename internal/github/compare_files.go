package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// patchedFile is a changed file as GitHub lists it for a commit and a comparison.
type patchedFile struct {
	Filename  string `json:"filename"`
	Previous  string `json:"previous_filename"` // only of a renamed one
	SHA       string `json:"sha"`               // of the content
	Patch     string `json:"patch"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

func scanFiles(files []patchedFile) (out []secscan.File, all bool) {
	for i := range files {
		out = append(out, secscan.File{Path: files[i].Filename, Was: files[i].Previous, Blob: files[i].SHA, Patch: files[i].Patch, Added: files[i].Additions, Removed: files[i].Deletions})
	}
	return out, len(files) < MaxCommitFiles
}

// Where head stands to base in a comparison; the others are "behind" and "diverged".
const (
	compareAhead     = "ahead"
	compareIdentical = "identical"
)

type comparison struct {
	Status string        `json:"status"`
	Files  []patchedFile `json:"files"`
}

// compare reads how head differs from base. known is false when one of them is gone.
func (r scanRepo) compare(ctx context.Context, base, head string) (out *comparison, known bool, err error) {
	if !reponame.ValidPart(r.owner) || !reponame.ValidPart(r.name) || !gitsha.Full(base) || !gitsha.Full(head) {
		return nil, false, errx.Validation("bad repo or commit sha")
	}
	out = &comparison{}
	// The first page has all the files that GitHub lists; the commits are not needed.
	path := "/repos/" + r.owner + "/" + r.name + "/compare/" + base + "..." + head + "?per_page=1&page=1"
	status, err := r.app.callUpTo(ctx, compareMaxBytes, http.MethodGet, path, "token "+r.token, nil, out)
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if errors.Is(err, errTooBig) {
		err = fmt.Errorf("%w: %w", secscan.ErrUnreadable, err)
	}
	return out, err == nil, err
}

// Against implements secscan.Repo. GitHub compares from the merge base, which for a
// commit and its parent is the parent.
func (r scanRepo) Against(ctx context.Context, parent, sha string) (*secscan.Commit, error) {
	c, known, err := r.compare(ctx, parent, sha)
	if err != nil {
		return nil, err
	}
	if !known || c.Status != compareAhead {
		return nil, fmt.Errorf("%w: no comparison with the parent", secscan.ErrUnreadable)
	}
	out := &secscan.Commit{}
	out.Files, out.All = scanFiles(c.Files)
	return out, nil
}

// Text implements secscan.Repo. It asks for the content by its id and not by the path: a path
// may hold a secret, and the address of each request goes into the log.
func (r scanRepo) Text(ctx context.Context, blob string) (string, error) {
	if !reponame.ValidPart(r.owner) || !reponame.ValidPart(r.name) {
		return "", errx.Validation("bad repo")
	}
	if !gitsha.Full(blob) {
		return "", fmt.Errorf("%w: no id of the content", secscan.ErrUnreadable)
	}
	var f struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		Size     int    `json:"size"`
	}
	status, err := r.app.callUpTo(ctx, blobAnswer, http.MethodGet, "/repos/"+r.owner+"/"+r.name+"/git/blobs/"+blob, "token "+r.token, nil, &f)
	if status == http.StatusNotFound || errors.Is(err, errTooBig) || err != nil && strings.Contains(err.Error(), "too_large") {
		return "", fmt.Errorf("%w: %w", secscan.ErrUnreadable, err)
	}
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil || f.Encoding != "base64" || len(data) != f.Size {
		return "", fmt.Errorf("github: content %s came incomplete (%d of %d bytes)", blob, len(data), f.Size)
	}
	return string(data), nil
}

// Stands implements secscan.Repo. GitHub also compares commits that no branch has any
// more, so that it knows sha says nothing: the branch has to be ahead of it.
func (r scanRepo) Stands(ctx context.Context, sha string) (bool, error) {
	head, err := r.Head(ctx)
	if err != nil || head == sha {
		return err == nil, err
	}
	c, known, err := r.compare(ctx, sha, head)
	if err != nil || !known {
		return false, err
	}
	return c.Status == compareAhead || c.Status == compareIdentical, nil
}
