package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Before a round of work the default branch is merged into the task's branch:
// the agent works on what is there now, and a conflict is solved by the agent
// that knows the work. It is always a merge, never a rebase, so the push of the
// branch stays a fast-forward. Every kind of run gets its folders through
// bringUpToDate; a take-over and a resume go on where their session was.

// What Folder.Behind says when the default branch is not in the task's branch.
const (
	behindConflict = "conflict" // the merge is begun and waits for the agent
	behindDirty    = "dirty"    // the folder has uncommitted changes
	behindTheirs   = "theirs"   // a person has a merge or rebase open in the worktree
	behindIgnored  = "ignored " // the merge would overwrite this file, which git ignores
)

// copiedDefault is where a run clone has the default branch of its checkout.
const copiedDefault = "refs/remotes/checkout/default"

// startsRound: a new agent goes to work. A take-over and a resume go on in the
// middle of one, and a check reads the default branch itself.
func startsRound(r *proto.Run) bool {
	return !r.TakeOver && r.ResumeSession == "" && (r.Mode != model.ModeAuto || !isCheck(runPipeline(r)))
}

// bringUpToDate brings the prepared folders to the newest commit of the default
// branch. A folder without work of its own moves there; into one with work it is
// merged. What the agent has to finish is kept in Folder.Behind for its prompt.
func (w *Workspace) bringUpToDate(ctx context.Context, runID string, folders Folders, prs []proto.MergedBranch) error {
	for _, dir := range folders.Repos {
		f, err := w.Reg.Find(dir)
		if err != nil {
			return err
		}
		if f.Behind, err = w.takeDefault(ctx, runID, f, prs); err != nil {
			return err
		}
		if err = w.Reg.Put(f); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) takeDefault(ctx context.Context, runID string, f *Folder, prs []proto.MergedBranch) (behind string, err error) {
	base, err := freshDefault(ctx, f.Checkout)
	if err != nil {
		return "", err
	}
	tip, err := Git(ctx, f.Checkout, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return "", err
	}
	if f.Kind == KindClone {
		if err = copyDefault(ctx, f, base); err != nil {
			return "", err
		}
	}
	if at, _ := Git(ctx, f.Path, "symbolic-ref", "--quiet", "HEAD"); at != headRefs+f.Branch { //nolint:errcheck // empty: detached
		return "", nil // a worktree that a person put on another branch
	}
	// In a worktree a person can have begun the same merge.
	if mergesDefault(ctx, f.Path, f.Checkout) && (f.Kind == KindClone || f.Behind == behindConflict) {
		return behindConflict, nil // the agent of an earlier run did not finish it
	}
	own, err := Git(ctx, f.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	if halfway(own) != "" {
		return behindTheirs, nil // a clone with one was refused before
	}
	dirty := uncommitted(ctx, f.Path)
	merged := w.mergedInto(ctx, runID, f.Repo, f.Branch, f.Checkout, prs)
	if f.Kind == KindWorktree {
		if err = catchUpWorktree(ctx, f, merged, dirty); err != nil {
			return "", err
		}
		f.MergedTip = mergedOnOrigin(ctx, f.Checkout, f.Branch, merged)
	}
	head, err := Git(ctx, f.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	switch {
	case isAncestor(ctx, f.Path, tip, head):
		return "", nil
	case dirty:
		return behindDirty, nil
	}
	hidden, err := ignoredInTheWay(ctx, f.Path, head, tip)
	switch {
	case err != nil:
		return "", err
	case hidden != "":
		return behindIgnored + hidden, nil
	case isAncestor(ctx, f.Path, head, tip):
		_, err = Git(ctx, f.Path, "merge", "--ff-only", "--quiet", tip)
		return "", err
	case merged.has(ctx, f.Checkout, head):
		return "", switchTo(ctx, f.Path, f.Branch, tip)
	}
	return mergeDefault(ctx, f, shortBranch(base), tip)
}

// copyDefault fetches the default branch of the checkout into a run clone. The
// clone was made safe before, and no agent has run in it since.
func copyDefault(ctx context.Context, f *Folder, base string) error {
	ref, err := Git(ctx, f.Checkout, "rev-parse", "--symbolic-full-name", base)
	if err != nil {
		return err
	}
	env := gitConfigEnv("protocol.file.allow", "always", "fetch.fsckObjects", "true")
	if _, err = GitEnv(ctx, f.Path, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", f.Checkout, "+"+ref+":"+copiedDefault); err != nil {
		return fmt.Errorf("fetch the default branch into the run clone: %w", err)
	}
	return nil
}

// mergeDefault merges the default branch into the task's branch. A conflict stays
// in the folder for the agent; after any other failure the folder is as it was.
func mergeDefault(ctx context.Context, f *Folder, name, tip string) (behind string, err error) {
	_, err = Git(ctx, f.Path,
		"-c", "user.name=iamhero runner", "-c", "user.email=agent@iamhero.dev", "-c", "commit.gpgsign=false", "-c", "rerere.enabled=false",
		"merge", "--no-ff", "--no-autostash", "--quiet", "-m", "Merge "+name+" into "+f.Branch, tip)
	if err == nil {
		return "", nil
	}
	if left, lerr := Git(ctx, f.Path, "ls-files", "--unmerged"); lerr == nil && left != "" && mergesDefault(ctx, f.Path, f.Checkout) {
		return behindConflict, nil
	}
	if _, aerr := Git(ctx, f.Path, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); aerr == nil {
		_, aerr = Git(ctx, f.Path, "merge", "--abort")
		err = errors.Join(err, aerr)
	}
	return "", fmt.Errorf("merge %s into %s: %w", name, f.Branch, err)
}

// mergesDefault reports whether the folder is in the middle of a merge of the
// default branch into its own one. What is merged is looked up in the checkout,
// which the agent cannot write to.
func mergesDefault(ctx context.Context, dir, checkout string) bool {
	own, err := Git(ctx, dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return false
	}
	file := filepath.Join(own, "MERGE_HEAD")
	if fi, serr := os.Lstat(file); serr != nil || !fi.Mode().IsRegular() || fi.Size() > 100 {
		return false // nothing is merged, or more than one commit at once
	}
	raw, err := os.ReadFile(file) //nolint:gosec // G304: a run folder from the runner's own registry
	if err != nil {
		return false
	}
	sha := strings.TrimSpace(string(raw))
	base, err := defaultBranch(ctx, checkout)
	return err == nil && fullSHA.MatchString(sha) && isAncestor(ctx, checkout, sha, base)
}

// catchUpWorktree moves a worktree to what was pushed to the task's branch, as
// catchUpClone does with a clone.
func catchUpWorktree(ctx context.Context, f *Folder, merged mergedHeads, dirty bool) error {
	to, err := behindOrigin(ctx, f.Checkout, f.Branch, merged)
	if err != nil || to == "" {
		return err
	}
	if isAncestor(ctx, f.Path, "HEAD", to) {
		_, err = Git(ctx, f.Path, "merge", "--ff-only", "--no-overwrite-ignore", "--quiet", to)
		return err
	}
	if dirty {
		return nil
	}
	return switchTo(ctx, f.Path, f.Branch, to)
}

// behindNote tells the agent what the runner could not finish. The folder may
// have changed since: an agent that is started again reads the same text.
func (w *Workspace) behindNote(ctx context.Context, dirs []string) string {
	var b strings.Builder
	for _, dir := range dirs {
		f, err := w.Reg.Find(dir)
		if err != nil {
			continue
		}
		ref := copiedDefault
		if f.Kind == KindWorktree {
			ref = "the default branch"
			if base, berr := defaultBranch(ctx, f.Checkout); berr == nil {
				ref = strings.TrimPrefix(base, "refs/remotes/")
			}
		}
		if file, ok := strings.CutPrefix(f.Behind, behindIgnored); ok {
			fmt.Fprintf(&b, "\nThe newest default branch was not merged into %s in %s: it brings %q, and a file that git ignores is there now and would be lost. Move that file away, then merge %s and solve the conflicts, if any. Never rebase.", f.Branch, dir, file, ref)
		}
		switch f.Behind {
		case behindTheirs:
			fmt.Fprintf(&b, "\nSomebody has a merge or rebase open in %s, begun before this run. It is not yours: do not finish it, abort it or commit over it. Ask the owner before you change anything there.", dir)
		case behindConflict:
			fmt.Fprintf(&b, "\nBefore you started, the default branch was merged into %s in %s, and there are conflicts. Solve them first: `git status` names the files. Keep what both sides meant, build and test, and commit the merge. Then do the task. Do not abort the merge, do not rebase and do not reset. When `git status` shows no merge in progress, this is done already.", f.Branch, dir)
			if f.Unserved {
				b.WriteString(unservedNote)
			}
		case behindDirty:
			fmt.Fprintf(&b, "\n%s has uncommitted changes of an earlier run, so the newest default branch was not merged into %s. Look at them first and commit what belongs to the task, then merge %s and solve the conflicts, if any. Never rebase.", dir, f.Branch, ref)
		}
	}
	return b.String()
}
