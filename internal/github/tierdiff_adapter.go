package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/tierdiff"
)

// TierDiffAPI lets the tier diff flow read diffs as the GitHub App.
type TierDiffAPI struct{ App *AppClient }

var _ tierdiff.GitHub = TierDiffAPI{}

// Open mints a read token for owner/name (bound to tenantID) and returns the
// repo seen through it.
func (t TierDiffAPI) Open(ctx context.Context, tenantID, repo string) (tierdiff.Repo, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := t.App.mintToken(ctx, ghinstall.PolicyRead(tenantID), owner, name, map[string]string{permContents: "read", "pull_requests": "read"})
	if errors.Is(err, ErrAppNoAccess) {
		return nil, fmt.Errorf("%w: %w", tierdiff.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	return tierRepo{app: t.App, token: tok, owner: owner, name: name}, nil
}

type tierRepo struct {
	app         *AppClient
	token       string
	owner, name string
}

func (r tierRepo) Pull(ctx context.Context, number int) (tierdiff.Pull, error) {
	pr, files, err := r.app.prWithFiles(ctx, r.token, r.owner, r.name, number)
	if err != nil {
		return tierdiff.Pull{}, err
	}
	p := tierdiff.Pull{Open: pr.State == "open", Merged: pr.Merged, HeadSHA: pr.Head.SHA}
	if !p.Open && !p.Merged {
		return p, nil // abandoned: its files are not read
	}
	if pr.ChangedFiles == 0 {
		p.Full = true
		return p, nil
	}
	if pr.ChangedFiles > MaxPRFiles {
		return p, nil // Full stays false: more files than are listed
	}
	p.Files = files.names
	// Full only when GitHub returned as many entries as the PR changes files:
	// the names of a rename must not stand in for a file that was not listed.
	p.Full = files.records == pr.ChangedFiles
	return p, nil
}

func (r tierRepo) Commit(ctx context.Context, sha string) (tierdiff.Commit, error) {
	files, full, err := r.app.ListCommitFiles(ctx, r.token, r.owner, r.name, sha)
	if err != nil {
		return tierdiff.Commit{}, err
	}
	return tierdiff.Commit{Files: files, Full: full}, nil
}
