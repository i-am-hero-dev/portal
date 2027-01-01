package runnercli

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A run continues the task's branch as it is on GitHub (HERO-302). Someone
// may have pushed to hero/<TASK> after the last run (a fix on the PR, a
// rebuilt asset); a run that started from the runner's older copy put the
// agent's work on the old tip, and its push was then refused. Before the
// agent starts:
//   - syncOrigin brings origin/hero/<TASK> into the checkout and moves the
//     checkout's hero/<TASK> forward to it when that is a fast-forward;
//   - catchUpClone moves a reused run clone forward the same way.
//
// A branch that went its own way on both sides is refused before the agent
// runs, with what to do; nothing is ever force-pushed or reset over work that
// is not merged. A side that holds only merged work (merged_branch.go) gives
// way to the other one.

// ErrDiverged: the task's branch and origin's both have commits the other
// lacks; the owner decides which to keep.
var ErrDiverged = errors.New("diverged")

// syncOrigin updates the checkout's hero/<TASK> from origin. A fetch that
// fails (no network, no access) is not fatal: the run continues from what
// the checkout has, as before; a push that then does not fast-forward
// still ends as "needs PR" with git's reason.
func syncOrigin(ctx context.Context, checkout, branch string, merged mergedHeads) error {
	to, err := behindOrigin(ctx, checkout, branch, merged)
	if err != nil || to == "" {
		return err
	}
	if head, _ := Git(ctx, checkout, "symbolic-ref", "--quiet", "HEAD"); head == headRefs+branch {
		return fmt.Errorf("%s is checked out in %s and is behind origin: pull it there first", branch, checkout)
	}
	// Compare-and-swap: only if nobody moved it meanwhile; "" = nobody made it.
	local, _ := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", headRefs+branch+"^{commit}") //nolint:errcheck // empty: no local branch yet
	_, err = Git(ctx, checkout, "update-ref", headRefs+branch, to, local)
	return err
}

// behindOrigin fetches the task's branch and returns origin's commit that the
// local one has to move to, "" when it is up to date or ahead.
func behindOrigin(ctx context.Context, checkout, branch string, merged mergedHeads) (string, error) {
	if bare, _ := Git(ctx, checkout, "rev-parse", "--is-bare-repository"); bare != "true" {
		// A mirror (bare) was fetched just now by source(); a checkout is the
		// owner's and fetches with the owner's git credentials.
		if _, ferr := Git(ctx, checkout, "fetch", "--quiet", "--no-tags", "origin",
			"+refs/heads/"+branch+":refs/remotes/origin/"+branch); ferr != nil {
			if strings.Contains(ferr.Error(), "couldn't find remote ref") {
				return "", nil // not on GitHub yet: nothing to continue
			}
			return "", nil //nolint:nilerr // offline: continue from the checkout's copy (see above)
		}
	}
	remote, rerr := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch+"^{commit}")
	if rerr != nil || remote == "" {
		return "", nil //nolint:nilerr // no origin copy of the branch
	}
	local, lerr := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if lerr != nil || local == "" {
		return remote, nil //nolint:nilerr // no local branch yet: it starts at origin's tip
	}
	switch {
	case local == remote, isAncestor(ctx, checkout, remote, local):
		return "", nil // same, or the runner's copy is ahead (its push fast-forwards)
	case merged.has(ctx, checkout, remote):
		return "", nil // the runner's copy has newer work, or is merged as well
	case isAncestor(ctx, checkout, local, remote), merged.has(ctx, checkout, local):
		return remote, nil
	}
	return "", fmt.Errorf("%w: %s in %s and origin/%s both have commits the other lacks; merge or rebase them (no force-push), then run again", ErrDiverged, branch, checkout, branch)
}

// catchUpClone fast-forwards a reused run clone to the checkout's branch.
// The clone was written by an agent: makeCloneSafe resets its config first
// (so no filter driver, hook or fsmonitor it set up is left to run on this
// checkout of files) and git runs with the safe flags; only a fast-forward
// is done.
func catchUpClone(ctx context.Context, dir, checkout, branch string, merged mergedHeads) error {
	// Before any host git or early return: an earlier run's agent may have
	// replaced .git with a gitdir: file or planted a config (HERO-330).
	if err := makeCloneSafe(dir, checkout); err != nil {
		return err
	}
	if err := backToBranch(ctx, dir, checkout, branch); err != nil {
		return err
	}
	tip, err := Git(ctx, checkout, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil || tip == "" {
		return nil //nolint:nilerr // no branch in the checkout: nothing to catch up to
	}
	head, err := Git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if head == tip {
		return nil
	}
	env := gitConfigEnv("protocol.file.allow", "always", "fetch.fsckObjects", "true")
	if _, err = GitEnv(ctx, dir, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", checkout,
		"+refs/heads/"+branch+":refs/remotes/checkout/"+branch); err != nil {
		return fmt.Errorf("fetch %s into the run clone: %w", branch, err)
	}
	switch {
	case isAncestor(ctx, dir, tip, head):
		return nil // the clone is ahead (work not fetched out yet)
	case mergesDefault(ctx, dir, checkout):
		return nil // git moves no branch with an open conflict; the agent solves it first
	case isAncestor(ctx, dir, head, tip):
		_, err = Git(ctx, dir, "merge", "--ff-only", "--no-overwrite-ignore", "--quiet", tip)
		return err
	case merged.has(ctx, checkout, tip):
		return nil // newer work of the clone that did not leave it yet
	case merged.has(ctx, checkout, head) && !uncommitted(ctx, dir):
		return switchTo(ctx, dir, branch, tip)
	}
	return fmt.Errorf("%w: the run folder %s and %s in %s both have commits the other lacks; remove the run folder (iamhero rm) or merge by hand", ErrDiverged, dir, branch, checkout)
}

// freshDefault is defaultBranch after a fetch of it, so that new work starts
// at the newest commit. Offline it is the copy the checkout has.
func freshDefault(ctx context.Context, checkout string) (string, error) {
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return "", err
	}
	name, tracked := strings.CutPrefix(base, originRefs)
	if bare, _ := Git(ctx, checkout, "rev-parse", "--is-bare-repository"); tracked && bare != "true" { //nolint:errcheck // unknown: fetched once more
		_, _ = Git(ctx, checkout, "fetch", "--quiet", "--no-tags", "origin", "+"+headRefs+name+":"+base) //nolint:errcheck // offline, see above
	}
	return base, nil
}

func isAncestor(ctx context.Context, dir, a, b string) bool {
	_, err := Git(ctx, dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}
