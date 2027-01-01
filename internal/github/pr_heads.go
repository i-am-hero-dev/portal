package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
)

// PRHeadsAPI reads pull requests as the GitHub App, with a token that can only read.
type PRHeadsAPI struct{ App *AppClient }

var _ delivery.PRHeads = PRHeadsAPI{}

// Head returns the last commit of a pull request, its state and its base.
func (p PRHeadsAPI) Head(ctx context.Context, tenantID, repo string, number int) (deliverymodel.Live, error) {
	pull, err := p.Pull(ctx, tenantID, repo, number)
	return pull.Live, err
}

// Pull is Head with the commit that the merge made and the number of commits.
func (p PRHeadsAPI) Pull(ctx context.Context, tenantID, repo string, number int) (pull deliverymodel.LivePull, err error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return pull, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := p.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read", "pull_requests": "read"})
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return pull, fmt.Errorf("%w: %w", delivery.ErrNoAccess, err)
	}
	if err != nil {
		return pull, err
	}
	pr, err := p.App.GetPR(ctx, tok, owner, name, number)
	if err != nil {
		return pull, err
	}
	pull.Live = deliverymodel.Live{SHA: pr.Head.SHA, State: pr.State, Base: deliverymodel.BaseOf(pr.Base.Ref, pr.Base.Repo.DefaultBranch)}
	pull.Commits, pull.BaseSHA = pr.Commits, pr.Base.SHA
	if pr.Merged {
		pull.State, pull.Merge = deliverymodel.PRMerged, pr.MergeCommitSHA // of an open one it is GitHub's trial merge
	}
	return pull, nil
}
