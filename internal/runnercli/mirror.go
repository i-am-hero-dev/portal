package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Mirrors (HERO-199): a machine with no checkout of a repo (a Linux box)
// gets its run folders from a bare mirror under
// <data>/mirrors/github.com/<owner>/<name>.git, made on the first run and
// fetched before every run. It is not `git clone --mirror`: that fetches
// +refs/*:refs/* and a prune would delete the hero/* branches the run
// worktrees stand on. Remote branches live in refs/remotes/origin/*, so
// origin/HEAD is the default branch and local branches are left alone.

// RepoTokens gives a short-lived token for one repo of a run (the hub's
// GitHub App token, as for delivery). Nil: public repos only.
type RepoTokens func(ctx context.Context, runID, repo string) (string, error)

// mirrorMu serialises git work on each mirror (two runs of one repo).
var mirrorMu sync.Map // path -> *sync.Mutex

func lockMirror(path string) func() {
	m, _ := mirrorMu.LoadOrStore(path, &sync.Mutex{})
	mu := m.(*sync.Mutex) //nolint:forcetypeassert // only *sync.Mutex is stored
	mu.Lock()
	return mu.Unlock
}

// mirrorDir is where repo's mirror lives.
func (w *Workspace) mirrorDir(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return filepath.Join(w.Cfg.DataDir, "mirrors", "github.com", owner, name+".git")
}

// source is the git dir run folders of repo come from: the owner's bound
// checkout, else the repo's mirror (made or fetched now).
func (w *Workspace) source(ctx context.Context, runID, repo string) (string, error) {
	checkout, err := w.Cfg.checkout(repo)
	if err == nil || !errors.Is(err, errNotBound) {
		return checkout, err
	}
	return w.mirror(ctx, runID, repo)
}

// mirror makes the mirror of repo once and fetches it.
func (w *Workspace) mirror(ctx context.Context, runID, repo string) (string, error) {
	if !validRepoName(repo) {
		return "", fmt.Errorf("bad repo name %q", repo)
	}
	dir := w.mirrorDir(repo)
	defer lockMirror(dir)()
	// Without a token (no App on the repo) a public repo still fetches;
	// a private one fails below and the token error is part of the reason.
	auth, tokErr := w.fetchEnv(ctx, runID, repo)
	env := auth.env
	if _, serr := os.Stat(filepath.Join(dir, "HEAD")); os.IsNotExist(serr) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("mirror dir: %w", err)
		}
		for _, args := range [][]string{
			{"init", "--quiet", "--bare"},
			{"remote", "add", "origin", githubURL + repo + ".git"},
		} {
			if _, err := Git(ctx, dir, args...); err != nil {
				return "", err
			}
		}
	}
	if _, err := GitEnv(ctx, dir, env, "fetch", "--quiet", "--prune", "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		err = errors.New(auth.scrub(err.Error())) // git may echo the header (HERO-213)
		if tokErr != nil {
			return "", fmt.Errorf("fetch the mirror of %s: %w (and no token: %v)", repo, err, tokErr)
		}
		return "", fmt.Errorf("fetch the mirror of %s: %w", repo, err)
	}
	// origin/HEAD = the remote's default branch, for the run's base.
	if _, err := GitEnv(ctx, dir, env, "remote", "set-head", "origin", "--auto"); err != nil {
		return "", fmt.Errorf("default branch of %s: %w", repo, err)
	}
	return dir, nil
}

// fetchEnv is the git environment for a fetch: the hub's repo token as an
// extra header (never on the command line), or nothing.
func (w *Workspace) fetchEnv(ctx context.Context, runID, repo string) (gitAuth, error) {
	if w.Tokens == nil {
		return gitAuth{}, nil
	}
	tok, err := w.Tokens(ctx, runID, repo)
	if err != nil {
		return gitAuth{}, fmt.Errorf("token to fetch %s: %w", repo, err)
	}
	return newGitAuth(tok), nil
}
