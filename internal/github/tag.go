package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

var _ release.Tagger = ReleaseAPI{}

// TagRelease implements release.Tagger. A tag that is there already is fine.
// GitHub refuses a commit whose workflow files differ from those of the default
// branch without the permission "Workflows: write", though a tag changes no file.
func (r ReleaseAPI) TagRelease(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, sha string, again bool) error {
	owner, name, err := commitOf(repo, sha)
	if err != nil {
		return err
	}
	tok, _, err := r.App.mintToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name, map[string]string{permContents: permWrite, "workflows": permWrite})
	if err != nil {
		return fmt.Errorf("token to tag a release: %w", err)
	}
	if again {
		if err = r.removeTag(ctx, tok, owner, name, release.TagName(sha)); err != nil {
			return err
		}
	}
	there, err := r.putTag(ctx, tok, owner, name, release.TagName(sha), sha)
	if err == nil || there && !again {
		return nil
	}
	if again && !there { // else GitHub still has the old one
		return fmt.Errorf("%w: %w", release.ErrOldTagGone, err)
	}
	return err
}

// commitOf splits owner/name and refuses what cannot go into a path of GitHub.
func commitOf(repo, sha string) (owner, name string, err error) {
	owner, name, _ = strings.Cut(repo, "/")
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !gitsha.Full(sha) {
		return "", "", errx.Validation("bad repo or commit sha")
	}
	return owner, name, nil
}

// putTag creates a tag. there: the error says that it exists already.
func (r ReleaseAPI) putTag(ctx context.Context, tok, owner, name, tag, sha string) (there bool, err error) {
	code, err := r.App.call(ctx, http.MethodPost, "/repos/"+owner+"/"+name+"/git/refs", "token "+tok, map[string]string{"ref": "refs/tags/" + tag, "sha": sha}, nil)
	return err != nil && code == http.StatusUnprocessableEntity && strings.Contains(err.Error(), "already exists"), err
}

// removeTag removes a tag; one that is gone is fine.
func (r ReleaseAPI) removeTag(ctx context.Context, tok, owner, name, tag string) error {
	code, err := r.App.call(ctx, http.MethodDelete, "/repos/"+owner+"/"+name+"/git/refs/tags/"+tag, "token "+tok, nil, nil)
	if err != nil && code == http.StatusUnprocessableEntity && strings.Contains(err.Error(), "does not exist") {
		return nil
	}
	return err
}
