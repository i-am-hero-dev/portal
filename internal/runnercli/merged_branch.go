package runnercli

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/proto"
)

// A squash or rebase merge puts new commits on the default branch: by git
// ancestry the task's branch looks unmerged for ever, and the next session
// would go on from it. The hub names the merged pull requests of the task; git
// here still has the last word.

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// mergedHeads are the commits at which a task's branch was merged into the
// default branch. A commit is merged when it is one of them or before one.
type mergedHeads []string

// has reports whether the commit holds nothing that is not merged; a merge of
// the default branch that the runner made is nothing either. What the checkout
// does not know counts as not merged.
func (m mergedHeads) has(ctx context.Context, checkout, commit string) bool {
	if commit == "" {
		return false
	}
	if slices.ContainsFunc(m, func(head string) bool { return isAncestor(ctx, checkout, commit, head) }) {
		return true
	}
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return false
	}
	past := []string{base}
	for _, head := range m {
		if _, err = Git(ctx, checkout, "cat-file", "-e", head+"^{commit}"); err == nil {
			past = append(past, head)
		}
	}
	n, err := ownCommits(ctx, checkout, commit, past...)
	return err == nil && n == 0
}

// mergedInto picks the pull requests of this repo and branch whose merge is in
// the default branch: one merged into another branch leaves the work out of it.
func (w *Workspace) mergedInto(ctx context.Context, runID, repo, branch, checkout string, prs []proto.MergedBranch) mergedHeads {
	prs = slices.DeleteFunc(slices.Clone(prs), func(p proto.MergedBranch) bool {
		return !strings.EqualFold(p.Repo, repo) || p.Branch != branch || !fullSHA.MatchString(p.Head) || !fullSHA.MatchString(p.Commit)
	})
	if len(prs) == 0 {
		return nil
	}
	base, err := freshDefault(ctx, checkout)
	if err != nil {
		return nil
	}
	var out mergedHeads
	for _, p := range prs {
		if !isAncestor(ctx, checkout, p.Commit, base) {
			continue
		}
		w.fetchCommit(ctx, runID, repo, checkout, p.Head)
		out = append(out, p.Head)
	}
	return out
}

// fetchCommit gets the last commit of a merged branch when the checkout lacks
// it: somebody else pushed it and GitHub removed the branch after the merge.
// Without it the branch counts as not merged, as before.
func (w *Workspace) fetchCommit(ctx context.Context, runID, repo, checkout, sha string) {
	if _, err := Git(ctx, checkout, "cat-file", "-e", sha+"^{commit}"); err == nil {
		return
	}
	var env []string
	if checkout == w.mirrorDir(repo) { // the owner's checkout has its own access
		auth, _ := w.fetchEnv(ctx, runID, repo) //nolint:errcheck // a public repo needs no token
		env = auth.env
	}
	_, _ = GitEnv(ctx, checkout, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "origin", sha) //nolint:errcheck // see above
}

// mergedOnOrigin is origin's tip of the branch when all of it is merged, else
// "". New work does not stand on that commit, so its push has to replace it.
func mergedOnOrigin(ctx context.Context, checkout, branch string, merged mergedHeads) string {
	tip, err := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch+"^{commit}")
	if err != nil || !merged.has(ctx, checkout, tip) {
		return ""
	}
	return tip
}

// switchTo puts a clean run clone with nothing but merged work on another
// commit of its branch.
func switchTo(ctx context.Context, dir, branch, commit string) error {
	_, err := Git(ctx, dir, "switch", "--quiet", "--no-overwrite-ignore", "-C", branch, commit)
	return err
}

// pushBranch pushes the folder's branch to GitHub. Work that started from the
// default branch after a squash merge cannot fast-forward the merged branch
// GitHub may still have. Only that very commit is replaced: git refuses when
// anybody pushed meanwhile.
func (w *Workspace) pushBranch(ctx context.Context, f *Folder, env []string) error {
	url, ref := w.Cfg.repoURL(f.Repo), headRefs+f.Branch
	_, err := GitEnv(ctx, f.Checkout, env, "push", url, ref+":"+ref)
	if err != nil && f.MergedTip != "" {
		_, err = GitEnv(ctx, f.Checkout, env, "push", "--force-with-lease="+ref+":"+f.MergedTip, url, ref+":"+ref)
	}
	if err == nil {
		markPushed(ctx, f.Checkout, f.Branch)
	}
	return err
}
