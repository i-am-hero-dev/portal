package runnercli

import (
	"context"
	"fmt"
)

// checkoutDefault puts a check run's clone on the source's current default
// branch. A run folder is reused per task and normally continues the
// task's branch; a check run reviews what is on the default branch now, so
// a branch left by an earlier run (an older main plus a verify commit)
// would show the reviewer old code. Check runs never deliver, so nothing
// of value is on that branch.
func checkoutDefault(ctx context.Context, dir, checkout, branch string) error {
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return err
	}
	ref, err := Git(ctx, checkout, "rev-parse", "--symbolic-full-name", base)
	if err != nil || ref == "" {
		return fmt.Errorf("default branch %s of %s: %w", base, checkout, err)
	}
	env := gitConfigEnv("protocol.file.allow", "always", "fetch.fsckObjects", "true")
	if _, err = GitEnv(ctx, dir, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", checkout,
		"+"+ref+":refs/remotes/checkout/default"); err != nil {
		return fmt.Errorf("fetch the default branch into the run clone: %w", err)
	}
	if _, err = Git(ctx, dir, "checkout", "--quiet", "--force", "-B", branch, "refs/remotes/checkout/default"); err != nil {
		return fmt.Errorf("check out the default branch: %w", err)
	}
	return nil
}

// checkoutDefaultAll does it for every repo folder of a check run.
func (w *Workspace) checkoutDefaultAll(ctx context.Context, f Folders) error {
	for _, dir := range f.Repos {
		fo, err := w.Reg.Find(dir)
		if err != nil {
			return err
		}
		if err = checkoutDefault(ctx, dir, fo.Checkout, fo.Branch); err != nil {
			return err
		}
	}
	return nil
}
