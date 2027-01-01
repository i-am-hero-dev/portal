package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/taskkey"
)

// Workspace makes and finds run folders under <dataDir>/runs.
type Workspace struct {
	Cfg *Config
	Reg *Registry
	Now func() time.Time
	// Tokens fetch private repos into mirrors (HERO-199); nil = public only.
	Tokens RepoTokens
	// warmDue is set by the daily upkeep in hello and by a stopped warm-up; the
	// lease loop takes it and starts one when no run is active (gocache_due.go).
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
// checkout (no clone); a later run of the same task reuses it. merged are the
// task's merged pull requests (merged_branch.go).
func (w *Workspace) Prepare(ctx context.Context, runID, taskKey string, repos []string, merged ...proto.MergedBranch) (Folders, error) {
	// The key goes into prompts, herdr labels and folder names: checked for
	// scratch runs too (HERO-159 review).
	if !taskkey.Valid(taskKey) {
		return Folders{}, fmt.Errorf("bad task key %q", taskKey)
	}
	if len(repos) == 0 {
		dir := filepath.Join(w.Cfg.DataDir, "runs", runID)
		if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // folders of the data folder from the runner's own config
			return Folders{}, fmt.Errorf("scratch folder: %w", err)
		}
		return Folders{Scratch: dir}, nil
	}
	var out Folders
	for _, repo := range repos {
		if !validRepoName(repo) {
			return out, fmt.Errorf("bad repo name %q", repo)
		}
		dir, err := w.worktree(ctx, runID, taskKey, repo, merged)
		if err != nil {
			return out, err
		}
		out.Repos = append(out.Repos, dir)
	}
	return out, nil
}

// worktree makes (or reuses) the task's worktree of repo.
func (w *Workspace) worktree(ctx context.Context, runID, taskKey, repo string, prs []proto.MergedBranch) (string, error) {
	checkout, err := w.source(ctx, runID, repo)
	if err != nil {
		return "", err
	}
	_, name, _ := strings.Cut(repo, "/")
	dir := filepath.Join(w.Cfg.DataDir, "runs", taskKey, name)
	branch := taskkey.Branch(taskKey)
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
	// Continue what is on GitHub's hero/<TASK>, unless all of it is merged.
	merged := w.mergedInto(ctx, runID, repo, branch, checkout, prs)
	if err = syncOrigin(ctx, checkout, branch, merged); err != nil {
		return "", err
	}
	base, err := freshDefault(ctx, checkout)
	if err != nil {
		return "", err
	}
	args := []string{"worktree", "add", "--quiet", "--no-track", "-B", branch, dir, base}
	if tip, terr := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", headRefs+branch); terr == nil && !isAncestor(ctx, checkout, tip, base) && !merged.has(ctx, checkout, tip) {
		args = []string{"worktree", "add", "--quiet", dir, branch}
	}
	if _, err := Git(ctx, checkout, args...); err != nil {
		return "", err
	}
	return dir, w.Reg.Put(&Folder{
		Path: dir, Repo: repo, TaskKey: taskKey, Branch: branch, Checkout: checkout,
		Kind: KindWorktree, CreatedAt: now, LastUsed: now, LiveRun: runID,
		MergedTip: mergedOnOrigin(ctx, checkout, branch, merged),
	})
}

// Release marks the run's repo folders idle (they stay until dropEnded or the sweep).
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

// Branches are named by their full refs wherever a commit is looked up.
const (
	headRefs   = "refs/heads/"
	originRefs = "refs/remotes/origin/"
)

// shortBranch is the name GitHub knows the branch of a full ref by.
func shortBranch(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, originRefs), headRefs)
}

// defaultBranch is origin's default branch as known locally (origin/HEAD),
// else main, as a full ref: git takes a short name for a tag before it looks at
// the branches. Nothing is fetched: the owner's checkout is only read.
func defaultBranch(ctx context.Context, checkout string) (string, error) {
	if ref, err := Git(ctx, checkout, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return ref, nil
	}
	for _, b := range []string{originRefs + "main", originRefs + "master", headRefs + "main", headRefs + "master"} {
		if _, err := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", b); err == nil {
			return b, nil
		}
	}
	return "", fmt.Errorf("%s: cannot find the default branch (origin/HEAD, main, master)", checkout)
}
