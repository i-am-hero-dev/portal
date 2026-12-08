package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The agent wrote the clone's .git inside the VM (HERO-157 review). Before
// the host reads it — fetching the branch out, checking it for uncommitted
// work, taking it over — the runner makes the .git one it trusts again:
//   - no symlink anywhere in .git (a ref or object pointing at a file of
//     the host would make upload-pack read it);
//   - .git/config replaced by a minimal one (no include.path, no remotes,
//     no filters or upload-pack settings the agent planted);
//   - objects/info/alternates, when present, = only the checkout's object
//     store (an alternate to another repo on the host would leak its
//     history into the fetch and then into the PR).
// The VM is down by then (HERO-158), so nothing changes it afterwards.

// minimalGitConfig is the clone's config after it is made safe.
const minimalGitConfig = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n"

// ErrUnsafeClone: the clone's .git cannot be trusted; the run's work is
// kept on disk but not fetched or delivered.
var ErrUnsafeClone = errors.New("the agent's clone is not safe to read")

// checkoutObjects is the object store of a checkout or a bare mirror.
func checkoutObjects(checkout string) string {
	if st, err := os.Stat(filepath.Join(checkout, ".git")); err == nil && st.IsDir() { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return filepath.Join(checkout, ".git", "objects")
	}
	return filepath.Join(checkout, "objects")
}

// makeCloneSafe applies the rules above to the clone at dir.
func makeCloneSafe(dir, checkout string) error {
	gitDir := filepath.Join(dir, ".git")
	st, err := os.Lstat(gitDir) //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
	if err != nil || !st.IsDir() {
		return fmt.Errorf("%w: %s/.git is not a folder", ErrUnsafeClone, dir)
	}
	err = filepath.WalkDir(gitDir, func(p string, d fs.DirEntry, werr error) error { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		if werr != nil {
			return werr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %s", ErrUnsafeClone, p)
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", ErrUnsafeClone, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(minimalGitConfig), 0o600); err != nil { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("reset the clone's config: %w", err)
	}
	// A clone made since HERO-221 has its own objects and no alternates;
	// one from before borrows from the checkout and keeps that (and only
	// that) alternate. An alternates file the agent added is reset the same.
	alt := filepath.Join(gitDir, "objects", "info", "alternates")
	if _, err := os.Lstat(alt); os.IsNotExist(err) { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return nil
	}
	if err := os.WriteFile(alt, []byte(checkoutObjects(checkout)+"\n"), 0o600); err != nil { //nolint:gosec // G703: run-folder and checkout paths from the runner's own registry
		return fmt.Errorf("reset the clone's alternates: %w", err)
	}
	return nil
}

// uncommitted says whether the clone's working tree has changes git would
// lose (modified or untracked files). It runs host git, which is safe only
// after makeCloneSafe: no config of the agent's, hooks and fsmonitor off.
func uncommitted(ctx context.Context, dir string) bool {
	out, err := Git(ctx, dir, "status", "--porcelain", "--untracked-files=normal")
	return err != nil || out != "" // an unreadable status counts as uncommitted
}
