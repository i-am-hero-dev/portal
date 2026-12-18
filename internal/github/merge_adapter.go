package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/automerge"
)

// MergeAPI lets the auto-merge flow (HERO-171) act as the GitHub App.
type MergeAPI struct{ App *AppClient }

var _ automerge.GitHub = MergeAPI{}

// Open mints a token for owner/name (the installation must be bound to
// tenantID) and returns the repo seen through it.
func (m MergeAPI) Open(ctx context.Context, tenantID, repo string) (automerge.Repo, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := m.App.MergeToken(ctx, tenantID, owner, name)
	if errors.Is(err, ErrAppNoAccess) {
		return nil, fmt.Errorf("%w: %w", automerge.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	return mergeRepo{app: m.App, token: tok, owner: owner, name: name}, nil
}

type mergeRepo struct {
	app         *AppClient
	token       string
	owner, name string
}

func (r mergeRepo) PullRequest(ctx context.Context, number int) (automerge.PRState, error) {
	pr, err := r.app.GetPR(ctx, r.token, r.owner, r.name, number)
	if err != nil {
		return automerge.PRState{}, err
	}
	st := automerge.PRState{
		Open: pr.State == "open", Merged: pr.Merged, Draft: pr.Draft,
		MergeableState: pr.MergeableState, HeadSHA: pr.Head.SHA, HeadRef: pr.Head.Ref,
		ChangedFiles: pr.ChangedFiles,
		BaseRef:      pr.Base.Ref, DefaultBranch: pr.Base.Repo.DefaultBranch,
		BaseRepo: pr.Base.Repo.FullName, HeadRepo: pr.Head.Repo.FullName,
	}
	// The gate refuses a PR that touches CI, recipe or agent settings, so it
	// needs the paths. A PR over the page size is not listed: the gate
	// blocks it by count. A failed listing is an error (retried), never
	// "no files" (HERO-263).
	// A merged PR is listed too: when a task has PRs in several repos, the
	// tier of the task is judged over all of them, the merged ones included.
	if (st.Open || st.Merged) && pr.ChangedFiles > 0 && pr.ChangedFiles <= MaxPRFiles {
		if st.Files, st.FileRecords, err = r.app.ListPRFilesRaw(ctx, r.token, r.owner, r.name, number); err != nil {
			return automerge.PRState{}, err
		}
	}
	return st, nil
}

func (r mergeRepo) CheckRuns(ctx context.Context, sha string) ([]automerge.Check, int, error) {
	runs, total, err := r.app.ListCheckRuns(ctx, r.token, r.owner, r.name, sha)
	if err != nil {
		return nil, 0, err
	}
	out := make([]automerge.Check, 0, len(runs))
	for _, c := range runs {
		out = append(out, automerge.Check{Name: c.Name, Status: c.Status, Conclusion: c.Conclusion, AppID: c.App.ID})
	}
	return out, total, nil
}

func (r mergeRepo) Merge(ctx context.Context, number int, sha, title string) error {
	err := r.app.SquashMerge(ctx, r.token, r.owner, r.name, number, sha, title)
	if errors.Is(err, ErrMergeRefused) {
		detail := strings.TrimPrefix(err.Error(), ErrMergeRefused.Error()+": ")
		return fmt.Errorf("%w (%s)", automerge.ErrMergeRefused, detail)
	}
	return err
}
