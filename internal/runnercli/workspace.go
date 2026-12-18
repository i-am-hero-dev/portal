package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"iamhero.dev/pkg/taskkey"
)

// Workspace makes and finds run folders under <dataDir>/runs.
type Workspace struct {
	Cfg *Config
	Reg *Registry
	Now func() time.Time
	// Tokens fetch private repos into mirrors (HERO-199); nil = public only.
	Tokens RepoTokens
	// warmDue is set by the daily upkeep in hello and taken by the lease
	// loop, which runs the Go cache warm-up when no run is going
	// (gocache_due.go).
	warmDue atomic.Bool
}

// Folders are the folders prepared for one run: the scratch folder when
// the task names no repo, else one per repo.
type Folders struct {
	Scratch string
	Repos   []string
}

// Main is the folder the run reports (the first repo, or scratch).
func (f Folders) Main() string {
	if len(f.Repos) > 0 {
		return f.Repos[0]
	}
	return f.Scratch
}

// Prepare makes the run's folders. Without repos: a scratch folder
// runs/<runID>, removed when the run ends. With repos: a git worktree per
// repo at runs/<TASK>/<name> on branch hero/<TASK>, made from the owner's
// checkout (no clone); a later run of the same task reuses it.
func (w *Workspace) Prepare(ctx context.Context, runID, taskKey string, repos []string) (Folders, error) {
	// The key goes into prompts, herdr labels and folder names: checked for
	// scratch runs too (HERO-159 review).
	if !taskkey.Valid(taskKey) {
		return Folders{}, fmt.Errorf("bad task key %q", taskKey)
	}
	if len(repos) == 0 {
		dir := filepath.Join(w.Cfg.DataDir, "runs", runID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Folders{}, fmt.Errorf("scratch folder: %w", err)
		}
		return Folders{Scratch: dir}, nil
	}
	var out Folders
	for _, repo := range repos {
		if !validRepoName(repo) {
			return out, fmt.Errorf("bad repo name %q", repo)
		}
		dir, err := w.worktree(ctx, runID, taskKey, repo)
		if err != nil {
			return out, err
		}
		out.Repos = append(out.Repos, dir)
	}
	return out, nil
}

// worktree makes (or reuses) the task's worktree of repo.
func (w *Workspace) worktree(ctx context.Context, runID, taskKey, repo string) (string, error) {
	checkout, err := w.source(ctx, runID, repo)
	if err != nil {
		return "", err
	}
	_, name, _ := strings.Cut(repo, "/")
	dir := filepath.Join(w.Cfg.DataDir, "runs", taskKey, name)
	branch := "hero/" + taskKey
	now := w.Now()
	if f, ferr := w.Reg.Find(dir); ferr == nil {
		if f.LiveRun != "" {
			return "", fmt.Errorf("%s is in use by run %s", dir, f.LiveRun)
		}
		if f.Kind != KindWorktree {
			// An agent wrote that clone: a host run (test, hands-on) must not
			// open it (HERO-157 review).
			return "", fmt.Errorf("%s is the clone of an earlier agent run: remove it first (iamhero rm), or take the run over", dir)
		}
		f.LastUsed, f.LiveRun = now, runID
		return dir, w.Reg.Put(f)
	}
	if _, serr := os.Stat(dir); serr == nil {
		return "", fmt.Errorf("%s exists but is not in runs.json: refusing to touch it", dir)
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("run folder parent: %w", err)
	}
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return "", err
	}
	args := []string{"worktree", "add", "--no-track", "-b", branch, dir, base}
	if _, err := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		args = []string{"worktree", "add", dir, branch} // the task's branch exists: continue it
	}
	if _, err := Git(ctx, checkout, args...); err != nil {
		return "", err
	}
	return dir, w.Reg.Put(&Folder{
		Path: dir, Repo: repo, TaskKey: taskKey, Branch: branch, Checkout: checkout,
		Kind: KindWorktree, CreatedAt: now, LastUsed: now, LiveRun: runID,
	})
}

// Release marks the run's repo folders idle (they stay until removal).
func (w *Workspace) Release(f Folders) error {
	now := w.Now()
	return w.Reg.Update(func(fs []Folder) []Folder {
		for i := range fs {
			for _, p := range f.Repos {
				if fs[i].Path == p {
					fs[i].LiveRun, fs[i].LastUsed = "", now
				}
			}
		}
		return fs
	})
}

// defaultBranch is origin's default branch as known locally (origin/HEAD),
// else main. Nothing is fetched: the owner's checkout is only read.
func defaultBranch(ctx context.Context, checkout string) (string, error) {
	if ref, err := Git(ctx, checkout, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return ref, nil
	}
	for _, b := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", b); err == nil {
			return b, nil
		}
	}
	return "", fmt.Errorf("%s: cannot find the default branch (origin/HEAD, main, master)", checkout)
}
