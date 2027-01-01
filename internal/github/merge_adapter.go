package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prci/runsays"
	"iamhero.dev/internal/prpolicy"
)

// MergeAPI lets the auto-merge flow (HERO-171) act as the GitHub App.
type MergeAPI struct{ App *AppClient }

var _ automerge.GitHub = MergeAPI{}

// Open mints a token for owner/name (the installation must be bound to
// tenantID) and returns the repo seen through it. A merge is nobody's own
// action, so in a shared tenant the connection's owner must have allowed it in
// the project.
func (m MergeAPI) Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (automerge.Repo, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	tok, _, err := m.App.MergeToken(ctx, &ghinstall.Use{TenantID: tenantID, ProjectID: projectID}, owner, name)
	if errors.Is(err, ErrAppNoAccess) || errors.Is(err, ghinstall.ErrNotLent) {
		return nil, fmt.Errorf("%w: %w", automerge.ErrNoAccess, err)
	}
	if err != nil {
		return nil, err
	}
	return mergeRepo{app: m.App, token: tok, owner: owner, name: name, use: ghinstall.Use{TenantID: tenantID, ProjectID: projectID}}, nil
}

type mergeRepo struct {
	app         *AppClient
	token       string
	owner, name string
	use         ghinstall.Use // for the calls that need another token
}

func (r mergeRepo) PullRequest(ctx context.Context, number int) (automerge.PRState, error) {
	pr, files, err := r.app.prWithFiles(ctx, r.token, r.owner, r.name, number)
	if err != nil {
		return automerge.PRState{}, err
	}
	st := mergeState(pr)
	st.Files, st.FileRecords = files.names, files.records
	return st, nil
}

// PullState implements automerge.Repo.
func (r mergeRepo) PullState(ctx context.Context, number int) (automerge.PRState, error) {
	pr, err := r.app.GetPR(ctx, r.token, r.owner, r.name, number)
	if err != nil {
		return automerge.PRState{}, err
	}
	return mergeState(pr), nil
}

func mergeState(pr *PRInfo) automerge.PRState {
	st := automerge.PRState{
		Open: pr.State == "open", Merged: pr.Merged, Draft: pr.Draft,
		MergeableState: pr.MergeableState, HeadSHA: pr.Head.SHA, HeadRef: pr.Head.Ref,
		ChangedFiles: pr.ChangedFiles,
		BaseSHA:      pr.Base.SHA, BaseRef: pr.Base.Ref, DefaultBranch: pr.Base.Repo.DefaultBranch,
		BaseRepo: pr.Base.Repo.FullName, HeadRepo: pr.Head.Repo.FullName,
	}
	for _, l := range pr.Labels {
		st.Labels = append(st.Labels, l.Name)
	}
	if pr.Merged {
		st.MergeSHA = pr.MergeCommitSHA
	}
	return st
}

// Rules reads both files with the token of the merge.
func (r mergeRepo) Rules(ctx context.Context) (prpolicy.Policy, error) {
	p, err := r.app.pullRequestRules(ctx, r.token, r.owner, r.name)
	if err != nil {
		return p, err
	}
	p.CI, err = r.app.ciRules(ctx, r.token, r.owner, r.name)
	return p, err
}

func (r mergeRepo) Label(ctx context.Context, number int, label string) error {
	return r.app.addLabel(ctx, r.token, r.owner, r.name, number, label)
}

func (r mergeRepo) Unlabel(ctx context.Context, number int, label string) error {
	return r.app.removeLabel(ctx, r.token, r.owner, r.name, number, label)
}

func (r mergeRepo) CheckRuns(ctx context.Context, sha string) ([]automerge.Check, int, error) {
	runs, total, err := r.app.ListCheckRuns(ctx, r.token, r.owner, r.name, sha)
	if err != nil {
		return nil, 0, err
	}
	out := make([]automerge.Check, 0, len(runs))
	for _, c := range runs {
		out = append(out, automerge.Check{ID: c.ID, URL: c.URL, Suite: c.Suite.ID, Name: c.Name, Status: c.Status, Conclusion: c.Conclusion, AppID: c.App.ID, StartedAt: c.StartedAt, CompletedAt: c.CompletedAt})
	}
	return out, total, nil
}

// Says reads the annotations of a check run.
func (r mergeRepo) Says(ctx context.Context, run int64) (runsays.Said, error) {
	all, err := r.app.annotations(ctx, r.token, r.owner, r.name, run)
	if err != nil {
		return runsays.Said{}, err
	}
	return runsays.Told(all), nil
}

func (r mergeRepo) Commits(ctx context.Context, number int) ([]automerge.Commit, error) {
	list, err := r.app.ListPRCommits(ctx, r.token, r.owner, r.name, number)
	if err != nil {
		return nil, err
	}
	out := make([]automerge.Commit, 0, len(list))
	for i := range list {
		out = append(out, automerge.Commit{Message: list[i].Commit.Message, Merge: len(list[i].Parents) > 1})
	}
	return out, nil
}

func (r mergeRepo) Merge(ctx context.Context, number int, sha string, msg automerge.Message) (string, error) {
	merged, err := r.app.SquashMerge(ctx, r.token, r.owner, r.name, number, sha, msg)
	if errors.Is(err, ErrMergeRefused) {
		detail := strings.TrimPrefix(err.Error(), ErrMergeRefused.Error()+": ")
		return "", fmt.Errorf("%w (%s)", automerge.ErrMergeRefused, detail)
	}
	return merged, err
}
