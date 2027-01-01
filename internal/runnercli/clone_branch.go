package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// backToBranch puts a reused run clone back on the task's branch. An earlier
// agent may have left it on a detached HEAD or on a branch of its own; only
// commits on the task's branch are read out, so the next agent's work would
// stay behind unseen. Nothing is lost on the way:
//   - commits made on top of the task's branch become part of it, unless some of
//     them came with the clone (the owner's own branch, one from GitHub): those
//     are not the task's work and must not be delivered as it;
//   - others keep a branch (their own, or keptBranch for a detached HEAD);
//   - uncommitted changes come along, and when git cannot carry them over the
//     run does not start. Nor does it, on any branch, over a merge or rebase
//     left halfway: the next commit would finish it with new work mixed in. Only
//     the runner's own merge of the default branch goes on, and the next agent is
//     told to finish it.
//
// The clone was made safe by the caller.
func backToBranch(ctx context.Context, dir, checkout, branch string) error {
	if what := halfway(filepath.Join(dir, ".git")); what != "" && !onDefaultMerge(ctx, dir, checkout, branch, what) {
		return fmt.Errorf("an earlier run left a %s halfway in %s: finish or abort it there, or remove the folder (iamhero rm); then run again", what, dir)
	}
	at, _ := Git(ctx, dir, "symbolic-ref", "--quiet", "HEAD") //nolint:errcheck // empty: detached
	if at == "refs/heads/"+branch {
		return nil
	}
	head, err := Git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return offBranch(dir, branch, err)
	}
	to := []string{"switch", "--quiet", "--no-overwrite-ignore", "--no-guess", branch}
	join := []string{"switch", "--quiet", "--no-overwrite-ignore", "-C", branch, head}
	tip, gone := Git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	switch {
	case gone != nil:
		if !madeHere(ctx, dir, startOf(ctx, checkout), head) {
			return offBranch(dir, branch, errors.New("the branch is gone and other work than the task's is checked out"))
		}
		to = join
	case madeHere(ctx, dir, tip, head):
		to = join
	case at == "":
		if _, err = Git(ctx, dir, "update-ref", "refs/heads/"+keptBranch(branch, head), head); err != nil {
			return offBranch(dir, branch, err)
		}
	}
	if _, err = Git(ctx, dir, to...); err != nil {
		return offBranch(dir, branch, err)
	}
	return nil
}

// onDefaultMerge: what is left halfway is the merge of the default branch into
// the task's branch that the runner began (branch_main.go).
func onDefaultMerge(ctx context.Context, dir, checkout, branch, what string) bool {
	at, _ := Git(ctx, dir, "symbolic-ref", "--quiet", "HEAD") //nolint:errcheck // empty: detached
	return what == "merge" && at == headRefs+branch && mergesDefault(ctx, dir, checkout)
}

// halfway names the git operation somebody began and did not finish, by the
// files in the git folder of the clone or worktree, "" when there is none. What
// cannot be read counts as begun.
func halfway(gitDir string) string {
	for _, m := range []struct{ file, what string }{
		{"MERGE_HEAD", "merge"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"sequencer", "cherry-pick or revert"},
		{"BISECT_LOG", "bisect"},
	} {
		if _, err := os.Lstat(filepath.Join(gitDir, m.file)); !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
			return m.what
		}
	}
	return ""
}

// madeHere reports whether head is on top of base and every commit between them
// was made in this clone. What came with the clone is under refs/remotes.
func madeHere(ctx context.Context, dir, base, head string) bool {
	if base == "" || !isAncestor(ctx, dir, base, head) {
		return false
	}
	all, err := Git(ctx, dir, "rev-list", "--count", base+".."+head)
	if err != nil {
		return false
	}
	own, err := Git(ctx, dir, "rev-list", "--count", base+".."+head, "--not", "--glob=refs/remotes/*")
	return err == nil && own == all
}

// startOf is the commit new work starts from, "" when it is not known.
func startOf(ctx context.Context, checkout string) string {
	name, err := defaultBranch(ctx, checkout)
	if err != nil {
		return ""
	}
	sha, _ := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", name+"^{commit}") //nolint:errcheck // empty: not known
	return sha
}

// keptBranch names the commits an agent left on a detached HEAD.
func keptBranch(branch, sha string) string { return "kept/" + branch + "-" + sha[:8] }

func offBranch(dir, branch string, err error) error {
	return fmt.Errorf("an earlier run left %s off the branch %s and it cannot be put back: commit or discard what is there and check out that branch, or remove the folder (iamhero rm); then run again: %w", dir, branch, err)
}
