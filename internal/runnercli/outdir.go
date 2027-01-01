package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The result of a task is not always code (HERO-311): a text, a document,
// a report. The agent reads the task and decides; the runner only looks at
// what the agent left:
//   - new commits in a repo: a branch and a pull request (as before);
//   - files in hero-out/ (in a repo run) or in the scratch folder: they are
//     attached to the task;
//   - both: both;
//   - nothing: the run does not go to review and its line says why
//     (HERO-280 went to review with nothing anybody could see).

// outDirName is the result folder at the root of the run's first repo. It
// is in the repo folder so the verify commands (mounted at /work) can check
// the text, and git ignores it, so a result is never committed by accident.
const outDirName = "hero-out"

// outDir is where the agent puts result files: hero-out/ in the first repo,
// or the scratch folder itself.
func outDir(f Folders) string {
	if len(f.Repos) > 0 {
		return filepath.Join(f.Repos[0], outDirName)
	}
	return f.Scratch
}

// prepareOutDir empties hero-out/ (a previous run of the task may have
// left files: they are not this run's result) and has git ignore it through
// the repo's info/exclude, which is never committed or pushed.
func prepareOutDir(ctx context.Context, f Folders) error {
	if len(f.Repos) == 0 {
		return nil // the scratch folder is new for every run
	}
	dir := outDir(f)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("clear %s: %w", outDirName, err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("make %s: %w", outDirName, err)
	}
	return excludeOutDir(ctx, f.Repos[0])
}

// excludeOutDir adds "/hero-out/" to the repo's info/exclude once. For a
// clone (.git is a folder) the file is opened through os.Root on .git, so a
// symlinked info/ or exclude the agent left cannot send the read or the
// append to a file outside the clone (HERO-330). A worktree (.git is a
// file the runner wrote itself) asks git where the exclude file is.
func excludeOutDir(ctx context.Context, repo string) error {
	gitDir := filepath.Join(repo, ".git")
	if st, err := os.Lstat(gitDir); err == nil && st.IsDir() { //nolint:gosec // G703: the run's own folder
		root, err := os.OpenRoot(gitDir)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		return appendExclude(root, "info/exclude")
	}
	p, err := Git(ctx, repo, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(repo, p)
	}
	root, err := os.OpenRoot(filepath.Dir(filepath.Dir(p)))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return appendExclude(root, "info/exclude")
}

// appendExclude adds the hero-out line to name inside root, once.
func appendExclude(root *os.Root, name string) error {
	line := "/" + outDirName + "/"
	b, err := root.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err = root.MkdirAll("info", 0o750); err != nil {
		return err
	}
	fh, err := root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		line = "\n" + line
	}
	if _, err := fh.WriteString(line + "\n"); err != nil {
		_ = fh.Close()
		return err
	}
	return fh.Close()
}

// hasCommits tells whether any run folder has commits past its default
// branch: what deliver would push. It looks in the run folder itself (the
// agent's clone), before FetchOut brings the branch to the checkout.
// Unknown counts as yes, so deliver decides as before.
func hasCommits(ctx context.Context, f Folders) bool {
	for _, dir := range f.Repos {
		base := copiedDefault // a clone's origin is the checkout, which can be behind
		if _, err := Git(ctx, dir, "rev-parse", "--verify", "--quiet", base); err != nil {
			if base, err = defaultBranch(ctx, dir); err != nil {
				return true
			}
		}
		if n, err := ownCommits(ctx, dir, "HEAD", base); err != nil || n != 0 {
			return true
		}
	}
	return false
}

// noResultWhy is the run line's reason when a green run left nothing to
// deliver; "" when it left commits or result files.
func (w *Workspace) noResultWhy(ctx context.Context, f Folders) string {
	// The clone is the agent's: it is made safe before host git reads it
	// (HERO-330). Unsafe or unknown counts as "has commits" (no verdict).
	for _, dir := range f.Repos {
		if fo, err := w.Reg.Find(dir); err == nil && fo.Kind == KindClone {
			if makeCloneSafe(dir, fo.Checkout) != nil {
				return ""
			}
		}
	}
	if hasCommits(ctx, f) {
		return ""
	}
	if files, err := resultFiles(outDir(f)); err != nil || len(files) > 0 {
		return ""
	}
	if len(f.Repos) > 0 {
		return "the agent left no result: no commits and no files in " + outDirName + "/; the task stays out of review"
	}
	return "the agent left no result files; the task stays out of review"
}
