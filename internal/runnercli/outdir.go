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

// excludeOutDir adds "/hero-out/" to the repo's info/exclude once.
func excludeOutDir(ctx context.Context, repo string) error {
	p, err := Git(ctx, repo, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(repo, p)
	}
	line := "/" + outDirName + "/"
	b, err := os.ReadFile(p) //nolint:gosec // G304: the run's own git folder
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	fh, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: the run's own git folder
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
		base, err := defaultBranch(ctx, dir)
		if err != nil {
			return true
		}
		n, err := Git(ctx, dir, "rev-list", "--count", base+"..HEAD")
		if err != nil || n != "0" {
			return true
		}
	}
	return false
}

// noResultWhy is the run line's reason when a green run left nothing to
// deliver; "" when it left commits or result files.
func noResultWhy(ctx context.Context, f Folders) string {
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
