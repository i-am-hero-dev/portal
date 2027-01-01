package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// ScanAPI reads the commits of a repo for the security scan. It can change nothing.
type ScanAPI struct{ App *AppClient }

var _ secscan.GitHub = ScanAPI{}

// OpenScan implements secscan.GitHub.
func (s ScanAPI) OpenScan(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (secscan.Repo, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := s.App.BranchReadToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, fmt.Errorf("%w: %w", secscan.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	return scanRepo{app: s.App, token: tok, owner: owner, name: name}, nil
}

type scanRepo struct {
	app                *AppClient
	token, owner, name string
}

// Head implements secscan.Repo.
func (r scanRepo) Head(ctx context.Context) (string, error) {
	return r.app.DefaultBranchHead(ctx, r.token, r.owner, r.name)
}

// Between implements secscan.Repo. GitHub compares from the merge base, so after a
// rewritten history the commits come from where the two lines parted.
func (r scanRepo) Between(ctx context.Context, base, head string, limit int) (shas []string, total int, known bool, err error) {
	commits, total, known, err := r.app.CommitsBetween(ctx, r.token, r.owner, r.name, base, head, limit)
	for i := range commits {
		shas = append(shas, commits[i].SHA)
	}
	if errors.Is(err, errTooBig) {
		err = fmt.Errorf("%w: %w", secscan.ErrUnreadable, err)
	}
	return shas, total, known, err
}

// Commit implements secscan.Repo.
func (r scanRepo) Commit(ctx context.Context, sha string) (*secscan.Commit, error) {
	if !reponame.ValidPart(r.owner) || !reponame.ValidPart(r.name) || !gitsha.Full(sha) {
		return nil, errx.Validation("bad repo or commit sha")
	}
	var out struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
		Files []patchedFile `json:"files"`
	}
	status, err := r.app.callUpTo(ctx, compareMaxBytes, http.MethodGet, "/repos/"+r.owner+"/"+r.name+"/commits/"+sha, "token "+r.token, nil, &out)
	if errors.Is(err, errTooBig) || err != nil && status == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("%w: %w", secscan.ErrUnreadable, err)
	}
	if err != nil {
		return nil, err
	}
	c := &secscan.Commit{}
	c.Files, c.All = scanFiles(out.Files)
	for i := range out.Parents {
		c.Parents = append(c.Parents, out.Parents[i].SHA)
	}
	return c, nil
}
