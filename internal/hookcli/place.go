package hookcli

import (
	"context"
	"path/filepath"
	"strings"
)

// startDir is the session's start folder with symlinks resolved, so the hub
// matches it with a folder rule written either way. "" when it is unknown.
func startDir(dir string) string {
	if dir == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return ""
	}
	return real
}

// repoRoot is the main checkout of the repository around dir. A worktree
// shares the main checkout's .git folder, so this names the project's folder
// also for a worktree that lives somewhere else. "" outside a repository, and
// for a submodule, whose .git folder sits inside another repository's.
func repoRoot(ctx context.Context, dir string) string {
	common := gitOut(ctx, dir, "rev-parse", "--git-common-dir")
	if common == "" {
		return ""
	}
	if !filepath.IsAbs(common) { // relative to dir, e.g. ".git" or "../.git"
		common = filepath.Join(dir, common)
	}
	root, ok := strings.CutSuffix(filepath.Clean(common), "/.git")
	if !ok {
		return ""
	}
	return startDir(root)
}
