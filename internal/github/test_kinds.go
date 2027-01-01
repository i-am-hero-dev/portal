package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/testtrain"
)

// TestKinds reads as the GitHub App which tests a repo has and what a commit changes.
type TestKinds struct{ App *AppClient }

var _ testtrain.Source = TestKinds{}

// Kinds reads the file at the head of the DEFAULT branch, whatever commit is tested: a
// commit must not change the command that tests it.
func (k TestKinds) Kinds(ctx context.Context, tenantID, repo string) ([]testtrain.Kind, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("bad repo %q", repo)
	}
	token, _, err := k.App.ReadToken(ctx, ghinstall.PolicyRead(tenantID), owner, name)
	if errors.Is(err, ErrAppNoAccess) {
		return nil, nil // no commit of it can be tested or reviewed either
	}
	if err != nil {
		return nil, err
	}
	sha, err := k.App.DefaultBranchHead(ctx, token, owner, name)
	if errors.Is(err, errEmptyRepo) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	body, found, err := k.App.ReadFile(ctx, token, owner, name, testtrain.KindsPath, sha)
	var folder *json.UnmarshalTypeError // GitHub answers with a list
	if errors.Is(err, errNotPlain) || errors.As(err, &folder) {
		return nil, fmt.Errorf("%w: %w", testtrain.ErrKinds, err) // the author is told, no retry helps
	}
	if err != nil || !found {
		return nil, err
	}
	return testtrain.ParseKinds(body)
}

// Files lists what the pull request changes, or without one the task's commits.
func (k TestKinds) Files(ctx context.Context, tenantID string, h *testtrain.Head) (files []string, complete bool, err error) {
	repo, err := TierDiffAPI(k).Open(ctx, tenantID, h.Repo)
	if err != nil {
		return nil, false, err
	}
	if h.PR != 0 {
		p, perr := repo.Pull(ctx, h.PR)
		if perr != nil {
			return nil, false, fmt.Errorf("read the files of PR #%d: %w", h.PR, perr)
		}
		// Pushed again since: the files are of another commit, so every kind runs.
		return p.Files, p.Full && p.HeadSHA == h.SHA, nil
	}
	complete = true
	for _, sha := range h.Commits {
		c, cerr := repo.Commit(ctx, sha)
		if cerr != nil {
			return nil, false, fmt.Errorf("read the files of %s: %w", sha, cerr)
		}
		files, complete = append(files, c.Files...), complete && c.Full
	}
	return files, complete && len(h.Commits) > 0, nil
}
