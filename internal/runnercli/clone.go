package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/pkg/taskkey"
)

// PrepareClones makes the folders of an auto run (HERO-158): per repo a
// `git clone --no-hardlinks` of the owner's checkout (or mirror) at
// runs/<TASK>/<name> on branch hero/<TASK>. Not a worktree: a worktree's
// .git points at the main repo by absolute path, which the container must
// not get writable. The clone has its own copy of every object (HERO-221):
// a gc of the mirror cannot break it, and no object file is shared with
// the checkout (a hardlink would let the agent rewrite the checkout's
// copy). Clones made before still borrow objects through alternates, so
// the checkout's .git/objects stays mounted read-only (ObjectDirs).
// Host git touches the clone only here, before the agent ever ran in it.
func (w *Workspace) PrepareClones(ctx context.Context, runID, taskKey string, repos []string) (Folders, error) {
	if len(repos) == 0 {
		return w.Prepare(ctx, runID, taskKey, nil)
	}
	if !taskkey.Valid(taskKey) {
		return Folders{}, fmt.Errorf("bad task key %q", taskKey)
	}
	var out Folders
	for _, repo := range repos {
		if !validRepoName(repo) {
			return out, fmt.Errorf("bad repo name %q", repo)
		}
		dir, err := w.clone(ctx, runID, taskKey, repo)
		if err != nil {
			return out, err
		}
		out.Repos = append(out.Repos, dir)
	}
	return out, nil
}

func (w *Workspace) clone(ctx context.Context, runID, taskKey, repo string) (string, error) {
	checkout, err := w.source(ctx, runID, repo)
	if err != nil {
		return "", err
	}
	_, name, _ := strings.Cut(repo, "/")
	dir := filepath.Join(w.Cfg.DataDir, "runs", taskKey, name)
	branch := "hero/" + taskKey
	// Continue what is on GitHub's hero/<TASK>, not an older copy (HERO-302).
	if err = syncOrigin(ctx, checkout, branch); err != nil {
		return "", err
	}
	if f, ferr := w.Reg.Find(dir); ferr == nil {
		if f.LiveRun != "" {
			return "", fmt.Errorf("%s is in use by run %s", dir, f.LiveRun)
		}
		if f.Kind != KindClone {
			return "", fmt.Errorf("%s is a worktree of an earlier hands-on or test run: remove it first (iamhero rm)", dir)
		}
		if err = catchUpClone(ctx, dir, checkout, branch); err != nil {
			return "", err
		}
		f.LastUsed, f.LiveRun, f.Fetched = w.Now(), runID, false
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
	start := base
	if _, gerr := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); gerr == nil {
		start = branch // the task's branch exists: continue it
	}
	sha, err := Git(ctx, checkout, "rev-parse", "--verify", start+"^{commit}")
	if err != nil {
		return "", err
	}
	if _, err = Git(ctx, filepath.Dir(dir), "clone", "--quiet", "--no-hardlinks", "--no-checkout", "--no-tags", checkout, dir); err != nil {
		return "", err
	}
	if _, err = Git(ctx, dir, "checkout", "--quiet", "-b", branch, sha); err != nil {
		return "", err
	}
	now := w.Now()
	return dir, w.Reg.Put(&Folder{
		Path: dir, Repo: repo, TaskKey: taskKey, Branch: branch, Checkout: checkout,
		Kind: KindClone, CreatedAt: now, LastUsed: now, LiveRun: runID,
	})
}

// ObjectDirs are the object stores the run's clones borrow from: mounted
// read-only at the same path so git inside the container finds them.
func (w *Workspace) ObjectDirs(f Folders) []string {
	var out []string
	for _, dir := range f.Repos {
		if fo, err := w.Reg.Find(dir); err == nil && fo.Kind == KindClone {
			out = append(out, checkoutObjects(fo.Checkout))
		}
	}
	return out
}

// FetchOut brings the agent's branch from each clone into the owner's
// checkout, where delivery pushes it from. The clone was written by the
// agent, so only a fetch reads it: git runs upload-pack in the clone, which
// does not run hooks or fsmonitor, and the safe flags travel to it in
// GIT_CONFIG_PARAMETERS. Only refs/heads/hero/<TASK> is taken.
func (w *Workspace) FetchOut(ctx context.Context, f Folders) []error {
	var errs []error
	for _, dir := range f.Repos {
		fo, err := w.Reg.Find(dir)
		if err != nil || fo.Kind != KindClone {
			continue
		}
		if err := makeCloneSafe(dir, fo.Checkout); err != nil {
			errs = append(errs, err)
			continue
		}
		env := gitConfigEnv("protocol.file.allow", "always", "fetch.fsckObjects", "true", "transfer.fsckObjects", "true")
		ref := "+refs/heads/" + fo.Branch + ":refs/heads/" + fo.Branch
		if _, err := GitEnv(ctx, fo.Checkout, env, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", dir, ref); err != nil {
			errs = append(errs, fmt.Errorf("fetch %s out of %s: %w", fo.Branch, dir, err))
			continue
		}
		fo.Fetched, fo.Uncommitted = true, uncommitted(ctx, dir)
		if err := w.Reg.Put(fo); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}
