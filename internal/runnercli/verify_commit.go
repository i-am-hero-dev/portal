package runnercli

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// The generate step's output is committed by the runner, on the host, in
// a clone the agent wrote (and that verify's own container can write). Git
// on the host may only read such a clone after makeCloneSafe has reset its
// .git (HERO-157): a planted filter, core.worktree or gpg.program in
// .git/config would otherwise run or read host files (HERO-285 review).
// And only what generate changed is committed: work the agent left
// uncommitted stays uncommitted, as before verify existed.

// cleanStatus makes the clone safe and returns its status before generate.
func cleanStatus(ctx context.Context, p *VerifyPlan) (map[string]string, error) {
	if p.Checkout == "" {
		return nil, fmt.Errorf("verify generate needs a clone of the run (this folder is not one)")
	}
	if err := makeCloneSafe(p.Folder, p.Checkout); err != nil {
		return nil, err
	}
	return gitStatus(ctx, p.Folder)
}

// commitGenerated commits the paths whose status generate changed; n is
// how many.
func commitGenerated(ctx context.Context, p *VerifyPlan, before map[string]string) (n int, err error) {
	if err = makeCloneSafe(p.Folder, p.Checkout); err != nil {
		return 0, err
	}
	after, err := gitStatus(ctx, p.Folder)
	if err != nil {
		return 0, err
	}
	var paths []string
	for path := range after {
		if _, dirty := before[path]; dirty {
			continue // the agent's own uncommitted change: not ours to commit
		}
		if slices.Contains(p.Protect, path) {
			continue // a protected file is never the runner's commit (HERO-285 review)
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return 0, nil
	}
	if _, err = Git(ctx, p.Folder, append([]string{"add", "--"}, paths...)...); err != nil {
		return 0, err
	}
	// --only: commit these paths and nothing the agent left staged.
	args := []string{
		"-c", "user.name=iamhero verify", "-c", "user.email=agent@iamhero.dev", "-c", "commit.gpgsign=false",
		"commit", "-q", "--no-verify", "-m", "chore: regenerate (iamhero verify)", "--only", "--",
	}
	_, err = Git(ctx, p.Folder, append(args, paths...)...)
	return len(paths), err
}

// gitStatus maps each changed or untracked path to its status code.
func gitStatus(ctx context.Context, dir string) (map[string]string, error) {
	out, err := gitBytes(ctx, dir, 4<<20, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	return parseStatusZ(string(out)), nil
}

// parseStatusZ reads `git status --porcelain=v1 -z`: "XY path" entries;
// a rename or copy (X or Y is R or C) is followed by an extra entry with the
// old path, which is skipped, not read as a path of its own.
func parseStatusZ(out string) map[string]string {
	st := map[string]string{}
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if len(e) <= 3 {
			continue
		}
		code := e[:2]
		st[e[3:]] = code
		if strings.ContainsAny(code, "RC") {
			i++ // the old path
		}
	}
	return st
}
